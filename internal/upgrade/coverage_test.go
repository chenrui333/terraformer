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
	"testing"
)

// A world maps folders to addresses to IDs.
type world map[string]map[string]string

var testIDs = []string{"vpc-0123456789abcdef0", "vpc-0123456789abcdef1", "vpc-0123456789abcdef2", "1", "2"}

func randomWorld(r *rand.Rand) world {
	w := world{}
	for _, folder := range []string{"a", "b", "c"}[:1+r.IntN(3)] {
		w[folder] = map[string]string{}
		for _, name := range []string{"x", "y", "z"} {
			if r.IntN(3) != 0 {
				w[folder][name] = testIDs[r.IntN(len(testIDs))]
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
		folder := []string{"a", "b", "c"}[r.IntN(3)]
		name := []string{"x", "y", "z"}[r.IntN(3)]
		switch r.IntN(4) {
		case 0:
			delete(next, folder)
		case 1:
			delete(next[folder], name)
		default:
			if next[folder] == nil {
				next[folder] = map[string]string{}
			}
			next[folder][name] = testIDs[r.IntN(len(testIDs))]
		}
	}
	return next
}

// write returns the arguments for a side. Some states are separate files, and
// some are missing.
func (w world) write(t *testing.T, r *rand.Rand, dir string) (folder string, states []string) {
	t.Helper()
	put := func(path string, data []byte) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(dir, "out", "empty", "main.tf"), nil)
	put(filepath.Join(dir, "out", "empty", "terraform.tfstate"), []byte(`{"version":4,"resources":[]}`))
	for name, objects := range w {
		config, resources := "", []any{}
		for _, address := range slices.Sorted(maps.Keys(objects)) {
			config += fmt.Sprintf("resource \"aws_vpc\" %q {\n}\n", address)
			resources = append(resources, map[string]any{"mode": "managed", "type": "aws_vpc", "name": address,
				"instances": []any{map[string]any{"attributes": map[string]any{"id": objects[address], "parent": name}}}})
		}
		state, err := json.Marshal(map[string]any{"version": 4, "resources": resources})
		if err != nil {
			t.Fatal(err)
		}
		put(filepath.Join(dir, "out", name, "main.tf"), []byte(config))
		switch r.IntN(8) {
		case 0:
		case 1:
			file := filepath.Join(dir, name+".tfstate")
			put(file, state)
			states = append(states, file)
		default:
			put(filepath.Join(dir, "out", name, "terraform.tfstate"), state)
		}
	}
	return filepath.Join(dir, "out"), states
}

// equal reports the same objects at the same addresses. A folder can have
// another name only if generated IDs prove that its objects are the same.
func (w world) equal(other world) bool {
	left := maps.Clone(other)
	maps.DeleteFunc(left, func(_ string, objects map[string]string) bool { return len(objects) == 0 })
	var renamed []map[string]string
	for folder, objects := range w {
		if len(objects) == 0 {
			continue
		}
		if maps.Equal(objects, left[folder]) {
			delete(left, folder)
			continue
		}
		for _, id := range objects {
			if len(id) == 1 {
				return false
			}
		}
		renamed = append(renamed, objects)
	}
	for _, objects := range renamed {
		found := false
		for folder, candidate := range left {
			if found = maps.Equal(objects, candidate); found {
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
		var in Input
		folder, states := old.write(t, r, filepath.Join(dir, "old"))
		in.Old, in.OldStates = []string{folder}, states
		folder, states = next.write(t, r, filepath.Join(dir, "new"))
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
	changes []any
	quiet   bool // no action
}

// planFor does what terraform plan would do for these addresses.
func planFor(state, config map[string]string) testPlan {
	p := testPlan{quiet: true, changes: []any{}}
	add := func(name string, before any, actions ...string) {
		p.changes = append(p.changes, map[string]any{"address": "aws_vpc." + name, "mode": "managed", "type": "aws_vpc", "name": name,
			"change": map[string]any{"actions": actions, "before": before, "after": map[string]any{}}})
		p.quiet = p.quiet && actions[0] == "no-op"
	}
	for _, name := range []string{"x", "y", "z"} {
		id, had := state[name]
		_, has := config[name]
		before := map[string]any{"id": id}
		switch {
		case had && has:
			add(name, before, "no-op")
		case had:
			add(name, before, "delete")
		case has:
			add(name, nil, "create")
		}
	}
	return p
}

// If a right set of plans has an action, a review with other plans must not
// show an empty list as if nothing would happen.
func TestQuietPlansMeanFullCoverage(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // repeatable input
	quiet := 0
	for i := range 800 {
		dir := t.TempDir()
		old := randomWorld(r)
		next := old.change(r, r.IntN(3))
		folders := []string{"a", "b", "c"}
		right, plans := true, []testPlan{}
		wrong := r.IntN(6)
		for _, folder := range folders {
			state, config := old[folder], next[folder]
			right = right && planFor(state, config).quiet
			if len(state)+len(config) == 0 || wrong == 1 && r.IntN(2) == 0 {
				continue // forgotten
			}
			switch wrong {
			case 2:
				state = next[folder] // planned inside of the new folder
			case 3:
				state = old[folders[r.IntN(3)]]
			case 4:
				config = next[folders[r.IntN(3)]]
			}
			p := planFor(state, config)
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
		folder, states := old.write(t, always, filepath.Join(dir, "old"))
		in.Old, in.OldStates = []string{folder}, states
		folder, states = next.write(t, always, filepath.Join(dir, "new"))
		in.New, in.NewStates = []string{folder}, states
		for n, p := range plans {
			data, err := json.Marshal(map[string]any{"format_version": "1.2", "terraform_version": "1.15.0", "planned_values": map[string]any{}, "resource_changes": p.changes})
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, fmt.Sprint(n, ".json"))
			if err := os.WriteFile(file, data, 0o600); err != nil {
				t.Fatal(err)
			}
			in.Plans = append(in.Plans, file)
		}
		report, err := Run(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if report.Result == Incomplete || report.Planned == nil || len(report.Planned.Findings) != 0 {
			continue
		}
		quiet++
		if !right {
			t.Fatalf("case %d, kind %d: an empty plan list for\nold %v\nnew %v\nplans %v", i, wrong, old, next, plans)
		}
	}
	t.Logf("%d quiet plans", quiet)
	if quiet < 50 {
		t.Errorf("only %d quiet plans, the test proves little", quiet)
	}
}
