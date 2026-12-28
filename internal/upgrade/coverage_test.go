// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An item is one resource of a state or a configuration.
type item struct {
	typ, id  string
	tag      string // a value that can change
	tainted  bool
	leftover string // ID of a deposed object
}

// key names the live object. Every database service lists the same clusters.
func (i item) key() string {
	if strings.HasSuffix(i.typ, "_cluster") {
		return i.id
	}
	return i.typ + " " + i.id
}

// proven reports an ID that only one object can have.
func (i item) proven() bool { return len(i.id) != 1 }

func (i item) attributes(folder string) map[string]any {
	values := map[string]any{"id": i.id, "parent": folder, "tags": map[string]string{}}
	if i.tag != "" {
		values["tags"] = map[string]string{"tag": i.tag}
	}
	if i.typ == "aws_rds_cluster" || i.typ == "aws_docdb_cluster" {
		values["arn"] = "arn:aws:rds:us-east-1:111111111111:cluster:" + i.id
		values["engine"] = map[bool]string{true: "docdb", false: "aurora-mysql"}[strings.HasPrefix(i.id, "docdb")]
	}
	return values
}

// A world maps folders to addresses to items.
type world map[string]map[string]item

var (
	testFolders = []string{"a", "b", "c"}
	testIDs     = map[string][]string{
		"aws_vpc":            {"vpc-0123456789abcdef0", "vpc-0123456789abcdef1", "vpc-0123456789abcdef2"},
		"aws_security_group": {"sg-0123456789abcdef0", "1", "2"},
		"aws_rds_cluster":    {"aurora-a", "aurora-b"},
		"aws_docdb_cluster":  {"docdb-a", "aurora-a", "aurora-b"}, // 0.21.0 wrote Aurora here
	}
	testTypes     = slices.Sorted(maps.Keys(testIDs))
	testAddresses = func() (all []string) {
		for _, typ := range testTypes {
			all = append(all, typ+".x", typ+".y")
		}
		return all
	}()
)

func randomItem(r *rand.Rand, address string) item {
	typ, _, _ := strings.Cut(address, ".")
	return item{typ: typ, id: testIDs[typ][r.IntN(len(testIDs[typ]))], tag: []string{"", "one", "two"}[r.IntN(3)]}
}

func randomWorld(r *rand.Rand) world {
	w := world{}
	for _, folder := range testFolders[:1+r.IntN(3)] {
		w[folder] = map[string]item{}
		for _, address := range testAddresses {
			if r.IntN(3) == 0 {
				w[folder][address] = randomItem(r, address)
			}
		}
	}
	return w
}

// change edits a copy a little, so that many pairs are almost equal.
func (w world) change(r *rand.Rand, edits int) world {
	next := world{}
	for folder, objects := range w {
		next[folder] = maps.Clone(objects)
	}
	for range edits {
		folder, address := testFolders[r.IntN(3)], testAddresses[r.IntN(len(testAddresses))]
		switch r.IntN(5) {
		case 0:
			if r.IntN(3) == 0 {
				delete(next, folder)
			}
		case 1:
			delete(next[folder], address)
		case 2: // another value of the same object
			if was, ok := next[folder][address]; ok {
				was.tag = []string{"", "one", "two"}[r.IntN(3)]
				next[folder][address] = was
			}
		default:
			if next[folder] == nil {
				next[folder] = map[string]item{}
			}
			next[folder][address] = randomItem(r, address)
		}
	}
	return next
}

// age gives an old state what a failed apply leaves behind.
func (w world) age(r *rand.Rand) {
	for _, folder := range testFolders {
		for _, address := range testAddresses {
			if was, ok := w[folder][address]; ok {
				switch r.IntN(20) {
				case 0:
					was.tainted = true
				case 1:
					was.leftover = "leftover"
				}
				w[folder][address] = was
			}
		}
	}
}

func putFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// write returns the folder and the states outside of it. With r, some states
// are separate files, and some are missing.
func (w world) write(t *testing.T, r *rand.Rand, dir string, imports map[string]map[string]bool) (folder string, states []string) {
	t.Helper()
	putFile(t, filepath.Join(dir, "out", "empty", "main.tf"), nil)
	putFile(t, filepath.Join(dir, "out", "empty", "terraform.tfstate"), []byte(`{"version":4,"resources":[]}`))
	for _, name := range slices.Sorted(maps.Keys(w)) {
		config, resources := "", []any{}
		for _, address := range slices.Sorted(maps.Keys(w[name])) {
			i := w[name][address]
			_, label, _ := strings.Cut(address, ".")
			config += fmt.Sprintf("resource %q %q {\n}\n", i.typ, label)
			if imports[name][address] {
				config += fmt.Sprintf("import {\n  to = %s\n  id = %q\n}\n", address, i.id)
			}
			current := map[string]any{"attributes": i.attributes(name)}
			if i.tainted {
				current["status"] = "tainted"
			}
			instances := []any{current}
			if i.leftover != "" {
				instances = append(instances, map[string]any{"deposed": "01234567", "attributes": map[string]any{"id": i.leftover}})
			}
			resources = append(resources, map[string]any{"mode": "managed", "type": i.typ, "name": label, "instances": instances})
		}
		state, err := json.Marshal(map[string]any{"version": 4, "resources": resources})
		if err != nil {
			t.Fatal(err)
		}
		putFile(t, filepath.Join(dir, "out", name, "main.tf"), []byte(config))
		place := 2
		if r != nil {
			place = r.IntN(8)
		}
		switch place {
		case 0:
		case 1:
			file := filepath.Join(dir, name+".tfstate")
			putFile(t, file, state)
			states = append(states, file)
		default:
			putFile(t, filepath.Join(dir, "out", name, "terraform.tfstate"), state)
		}
	}
	return filepath.Join(dir, "out"), states
}

// sameObjects ignores values that can change.
func sameObjects(a, b map[string]item) bool {
	return maps.EqualFunc(a, b, func(a, b item) bool { return a.typ == b.typ && a.id == b.id })
}

// equal reports the same objects at the same addresses. A folder can have
// another name only if the ID of one of its objects proves that it is the same.
func (w world) equal(other world) bool {
	left := maps.Clone(other)
	maps.DeleteFunc(left, func(_ string, objects map[string]item) bool { return len(objects) == 0 })
	var renamed []map[string]item
	for folder, objects := range w {
		if len(objects) == 0 {
			continue
		}
		if sameObjects(objects, left[folder]) {
			delete(left, folder)
			continue
		}
		if !slices.ContainsFunc(slices.Collect(maps.Values(objects)), item.proven) {
			return false
		}
		renamed = append(renamed, objects)
	}
	for _, objects := range renamed {
		found := false
		for folder, candidate := range left {
			if found = sameObjects(objects, candidate); found {
				delete(left, folder)
				break
			}
		}
		if !found {
			return false
		}
	}
	return len(left) == 0
}

// A report without findings must be proof: both sides have the same objects
// with the same IDs at the same addresses of the same folders.
func TestNoFindingsMeansEqualSides(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // repeatable input
	quiet := 0
	for i := range 800 {
		dir := t.TempDir()
		old := randomWorld(r)
		next := old.change(r, r.IntN(4))
		if r.IntN(4) == 0 {
			old.age(r)
		}
		var in Input
		folder, states := old.write(t, r, filepath.Join(dir, "old"), nil)
		in.Old, in.OldStates = []string{folder}, states
		folder, states = next.write(t, r, filepath.Join(dir, "new"), nil)
		in.New, in.NewStates = []string{folder}, states
		report, err := Run(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if report.Result != NoFindings {
			continue
		}
		quiet++
		if !old.equal(next) {
			t.Fatalf("case %d: no findings for\nold %v %v\nnew %v %v", i, old, in.OldStates, next, in.NewStates)
		}
	}
	t.Logf("%d quiet reports", quiet)
	if quiet < 50 {
		t.Errorf("only %d quiet reports, the test proves little", quiet)
	}
}

type testPlan struct {
	drift, changes []any
	quiet          bool // no action
}

// planFor does what terraform plan does with a state, a configuration and the
// live objects: it refreshes the state first, then compares.
func planFor(folder string, state, config map[string]item, live map[string]item, imports map[string]bool) testPlan {
	p := testPlan{quiet: true, drift: []any{}, changes: []any{}}
	for _, address := range testAddresses {
		was, had := state[address]
		want, has := config[address]
		typ, name, _ := strings.Cut(address, ".")
		entry := func(before, after any, actions ...string) map[string]any {
			return map[string]any{"address": address, "mode": "managed", "type": typ, "name": name,
				"change": map[string]any{"actions": actions, "before": before, "after": after}}
		}
		add := func(before, after any, actions ...string) map[string]any {
			e := entry(before, after, actions...)
			p.changes = append(p.changes, e)
			p.quiet = p.quiet && actions[0] == "no-op"
			return e
		}
		if was.leftover != "" {
			add(map[string]any{"id": was.leftover}, nil, "delete")["deposed"] = "01234567"
		}
		now, exists := live[was.key()]
		if had && !exists {
			p.drift = append(p.drift, entry(was.attributes(folder), nil, "delete"))
			had = false
		} else if had && now.tag != was.tag {
			p.drift = append(p.drift, entry(was.attributes(folder), now.attributes(folder), "update"))
		}
		switch {
		case had && has && was.tainted:
			add(now.attributes(folder), want.attributes(folder), "delete", "create")
		case had && has && now.tag != want.tag:
			add(now.attributes(folder), want.attributes(folder), "update")
		case had && has:
			add(now.attributes(folder), now.attributes(folder), "no-op")
		case had:
			add(now.attributes(folder), nil, "delete")
		case has && imports[address]:
			add(want.attributes(folder), want.attributes(folder), "no-op")["change"].(map[string]any)["importing"] = map[string]any{"id": want.id}
		case has:
			add(nil, want.attributes(folder), "create")
		}
	}
	return p
}

// If a right set of plans has an action, a review with other plans must not
// show an empty list as if nothing would happen. Right plans must be accepted.
func TestPlansCoverTheOldState(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // repeatable input
	quiet, accepted := 0, 0
	for i := range 1200 {
		dir := t.TempDir()
		old := randomWorld(r)
		next := old.change(r, r.IntN(4))
		if r.IntN(3) == 0 {
			old.age(r)
		}
		// The new output has the live objects. Others are gone, or a filter
		// left them out.
		live := map[string]item{}
		for _, w := range []world{next, old} {
			for _, folder := range testFolders {
				for _, address := range testAddresses {
					if o, ok := w[folder][address]; ok {
						if _, ok := live[o.key()]; !ok && (next.has(o) || r.IntN(2) == 0) {
							live[o.key()] = item{typ: o.typ, id: o.id, tag: o.tag}
						}
					}
				}
			}
		}
		wrong := r.IntN(9)
		if wrong == 8 {
			clear(live) // planned with another account
		}
		imports := map[string]map[string]bool{}
		right, plans := true, []testPlan{}
		complete := true // each old folder has a new one that can be planned
		for _, folder := range testFolders {
			state, config := old[folder], next[folder]
			imports[folder] = map[string]bool{}
			for address := range config {
				if _, had := state[address]; !had && len(address)%2 == i%2 {
					imports[folder][address] = true
				}
			}
			complete = complete && (len(state) == 0 || len(config) != 0)
			right = right && planFor(folder, state, config, live, imports[folder]).quiet
			if len(state)+len(config) == 0 || wrong == 1 && r.IntN(2) == 0 {
				continue // forgotten
			}
			switch wrong {
			case 2:
				state = next[folder] // planned inside of the new folder
			case 3:
				state = old[testFolders[r.IntN(3)]]
			case 4:
				config = next[testFolders[r.IntN(3)]]
			}
			p := planFor(folder, state, config, live, imports[folder])
			if wrong == 5 && len(p.changes) != 0 {
				p.changes = p.changes[1:] // -target
			}
			plans = append(plans, p)
		}
		if len(plans) == 0 {
			continue
		}
		in := Input{}
		always := rand.New(rand.NewPCG(uint64(i), 0)) //nolint:gosec // repeatable input
		if wrong > 5 {
			always = nil // all states are there
		}
		folder, states := old.write(t, always, filepath.Join(dir, "old"), nil)
		in.Old, in.OldStates = []string{folder}, states
		folder, states = next.write(t, always, filepath.Join(dir, "new"), imports)
		in.New, in.NewStates = []string{folder}, states
		for n, p := range plans {
			// The same order as in Terraform.
			data, err := json.Marshal(struct {
				Format  string         `json:"format_version"`
				Version string         `json:"terraform_version"`
				Values  map[string]any `json:"planned_values"`
				Drift   []any          `json:"resource_drift"`
				Changes []any          `json:"resource_changes"`
			}{"1.2", "1.15.0", map[string]any{}, p.drift, p.changes})
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, fmt.Sprint(n, ".json"))
			putFile(t, file, data)
			in.Plans = append(in.Plans, file)
		}
		report, err := Run(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		about := func() string {
			return fmt.Sprintf("case %d, kind %d\nold %v\nnew %v\nlive %v\nplans %v", i, wrong, old, next, live, plans)
		}
		if report.Planned == nil {
			t.Fatalf("no planned findings: %s", about())
		}
		acts := slices.ContainsFunc(report.Planned.Findings, func(f Finding) bool { return f.Effect != None })
		if wrong == 8 {
			missed := slices.ContainsFunc(report.Evidence, func(g Gap) bool { return g.Code == "plan-misses-object" })
			for _, objects := range old {
				for _, o := range objects {
					if o.proven() && next.has(o) && !missed {
						t.Fatalf("nothing says that the plan did not find the objects: %s", about())
					}
				}
			}
		}
		if always == nil && complete && wrong != 8 {
			accepted++
			for _, gap := range report.Evidence {
				if strings.Contains(gap.Code, "plan") {
					t.Fatalf("right plans are %s: %s", gap.Code, about())
				}
			}
			if acts == right {
				t.Fatalf("right plans, wrong findings %+v: %s", report.Planned.Findings, about())
			}
		}
		if report.Result == Incomplete || acts {
			continue
		}
		quiet++
		if !right {
			t.Fatalf("an empty plan list: %s", about())
		}
	}
	t.Logf("%d quiet plans, %d right sets", quiet, accepted)
	if quiet < 50 || accepted < 150 {
		t.Errorf("only %d quiet plans and %d right sets, the test proves little", quiet, accepted)
	}
}

func (w world) has(o item) bool {
	for _, objects := range w {
		for _, i := range objects {
			if i.key() == o.key() {
				return true
			}
		}
	}
	return false
}
