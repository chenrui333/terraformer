// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
)

var errPlan = errors.New("plan cannot be read")

// planChange has the fields of a change that a finding needs. The values stay
// raw and are dropped with it.
type planChange struct {
	Address  string `json:"address"`
	Previous string `json:"previous_address"`
	Module   string `json:"module_address"`
	Mode     string `json:"mode"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Deposed  string `json:"deposed"`
	Change   struct {
		Importing jsontext.Value   `json:"importing"`
		Actions   []string         `json:"actions"`
		Before    jsontext.Value   `json:"before"`
		After     jsontext.Value   `json:"after"`
		Unknown   jsontext.Value   `json:"after_unknown"`
		Paths     []jsontext.Value `json:"replace_paths"`
	} `json:"change"`
}

// A plan has what is needed to check which inputs it covers.
type plan struct {
	current map[string]bool   // addresses of the configuration, without index
	prior   map[string]*prior // state before the plan, by address and deposed key
	acts    map[string]bool   // addresses that the plan replaces, deletes or forgets
	used    bool              // it belongs to a new folder
	fits    bool              // it has exactly the resources of a new folder
}

type prior struct {
	identity
	blank   string // names of attributes without a value, joined by spaces
	drift   bool   // from before the refresh
	claimed bool
}

func (r *review) readPlans(ctx context.Context, in Input, news objectIndex) error {
	var opened []os.FileInfo
	for _, path := range in.Plans {
		f, err := os.Open(path)
		if err != nil {
			return InputError{"--plan", err}
		}
		if info, err := f.Stat(); err == nil {
			if slices.ContainsFunc(opened, func(other os.FileInfo) bool { return os.SameFile(info, other) }) {
				_ = f.Close()
				return errors.New("the same plan is supplied twice")
			}
			opened = append(opened, info)
		}
		err = r.readPlan(ctx, f, &news)
		_ = f.Close() // only read
		if err != nil {
			return err
		}
	}
	if len(r.plans) != 0 {
		if len(in.New)+len(in.NewStates) != 0 {
			r.coverFolders()
		}
		r.coverStates()
	}
	return nil
}

// readPlan reports what a plan says. It streams the changes, because a plan
// repeats every value several times.
func (r *review) readPlan(ctx context.Context, src io.Reader, news *objectIndex) error {
	var format, terraform string
	complete, finished, planned, state := true, true, false, false
	d := jsontext.NewDecoder(bufio.NewReaderSize(src, 64<<10))
	unknown, missed := 0, 0
	p := &plan{current: make(map[string]bool), prior: make(map[string]*prior), acts: make(map[string]bool)}
	// Findings of a damaged plan would look complete. Keep none of them.
	groups := r.groups
	r.groups = make(map[group]*collected)
	err := members(d, func(name string) error {
		switch name {
		case "format_version":
			return json.UnmarshalDecode(d, &format)
		case "terraform_version":
			return json.UnmarshalDecode(d, &terraform)
		case "errored":
			var errored bool
			err := json.UnmarshalDecode(d, &errored)
			finished = finished && !errored
			return err
		case "complete":
			return json.UnmarshalDecode(d, &complete)
		case "deferred_changes":
			var deferred []jsontext.Value
			err := json.UnmarshalDecode(d, &deferred)
			finished = finished && len(deferred) == 0
			return err
		case "planned_values":
			planned = true
		case "values":
			state = true // state as JSON has the same versions, but no changes
		case "resource_changes", "resource_drift":
			if t, err := d.ReadToken(); err != nil || t.Kind() != jsontext.KindBeginArray {
				return errPlan
			}
			for d.PeekKind() != jsontext.KindEndArray {
				if err := ctx.Err(); err != nil {
					return err
				}
				var c planChange
				if err := json.UnmarshalDecode(d, &c); err != nil {
					return err
				}
				if c.Address == "" || c.Type == "" || c.Mode != "managed" && c.Mode != "data" || len(c.Change.Actions) == 0 {
					return errPlan
				}
				if c.Mode == "data" {
					continue
				}
				if name == "resource_drift" {
					p.record(&c, true)
					if !slices.Equal(c.Change.Actions, []string{"delete"}) || c.Deposed != "" {
						continue
					}
					if r.imported(&c, news) {
						missed++
					} else {
						r.find(&group{class: fromPlan, code: "already-gone", effect: None, typ: c.Type}, c.before(), "", "", 0, about{})
					}
					continue
				}
				if !r.planned(&c, p, news) {
					unknown++
				}
			}
			_, err := d.ReadToken()
			return err
		}
		return d.SkipValue()
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		if _, tail := d.ReadToken(); !errors.Is(tail, io.EOF) {
			err = errPlan
		}
	}
	found := r.groups
	r.groups = groups
	if err != nil || !strings.HasPrefix(format, "1.") || terraform == "" || !planned || state {
		r.new.gaps["unreadable-plan"]++
		return nil //nolint:nilerr // the report has the gap
	}
	for g, c := range found {
		if known := groups[g]; known != nil {
			known.count += c.count
			known.refs = append(known.refs, c.refs...)
		} else {
			groups[g] = c
		}
	}
	r.plans = append(r.plans, p)
	r.version("plan", "terraform", terraform)
	if !finished || !complete {
		r.new.gaps["incomplete-plan"]++
	}
	r.new.count("unknown-plan-action", unknown)
	r.new.count("plan-misses-object", missed)
	return nil
}

// imported reports that the new output has the object of a change. A small ID
// can repeat, so it counts only at the same address.
func (r *review) imported(c *planChange, news *objectIndex) bool {
	id := c.identity(c.Type)
	return slices.ContainsFunc(news.all(id.key), func(j int32) bool {
		n := &r.new.objects[j]
		return id.compatible(&n.identity) && (id.opaque || id.sameARN(&n.identity) || n.address == c.Address || n.address == c.Previous)
	})
}

// before returns the address in the state that the plan started from.
func (c *planChange) before() string {
	if c.Previous != "" {
		return c.Previous
	}
	return c.Address
}

func instance(address, deposed string) string {
	if deposed != "" {
		address += " " + deposed
	}
	return address
}

// record keeps what the coverage checks need. The plan refreshes its state
// first, and drift has what the state said before.
func (p *plan) record(c *planChange, drift bool) {
	key := instance(c.before(), c.Deposed)
	if !drift && c.Deposed == "" {
		actions := c.Change.Actions
		if !slices.Equal(actions, []string{"delete"}) && !slices.Equal(actions, []string{"forget"}) {
			base := c.Type + "." + c.Name
			if c.Module != "" {
				base = c.Module + "." + base
			}
			p.current[base] = true
		}
	}
	if slices.ContainsFunc(c.Change.Actions, func(action string) bool { return action == "delete" || action == "forget" }) {
		p.acts[key] = true
	}
	if known := p.prior[key]; known != nil && known.drift && !drift || len(c.Change.Importing) != 0 && c.Change.Importing.Kind() != jsontext.KindNull {
		return // an imported object was not in the state
	}
	var values map[string]jsontext.Value
	if json.Unmarshal(c.Change.Before, &values) != nil || values == nil {
		return
	}
	var blank []string
	for name, value := range values {
		if empty(value) {
			blank = append(blank, name)
		}
	}
	slices.Sort(blank)
	typ := c.Type
	if c.Previous != "" {
		typ = typeOf(c.Previous) // the state that the plan started from has this one
	}
	p.prior[key] = &prior{identity: c.identity(typ), blank: strings.Join(blank, " "), drift: drift}
}

func (c *planChange) identity(typ string) (id identity) {
	raw := c.Change.Before
	var values struct{ ID, ARN, Region, Manifest jsontext.Value }
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject || json.Unmarshal(raw, &values, json.MatchCaseInsensitiveNames(true)) != nil {
		return id
	}
	text := func(raw jsontext.Value) (s string) {
		if raw.Kind() == jsontext.KindString {
			_ = json.Unmarshal(raw, &s)
		}
		return s
	}
	name := text(values.ID)
	if name == "" && c.Type == "kubernetes_manifest" && len(values.Manifest) != 0 {
		name = manifestID(values.Manifest)
	}
	return identify(typ, name, text(values.ARN), text(values.Region))
}

// coverFolders checks that each new folder has a plan with exactly its
// resources. Two folders can have the same addresses, so a plan counts once.
func (r *review) coverFolders() {
	folders := make([][]string, len(r.new.roots))
	for at := range r.new.blocks {
		folders[at.root] = append(folders[at.root], at.address)
	}
	fits := func(p *plan, addresses []string) bool {
		return len(p.current) == len(addresses) && !slices.ContainsFunc(addresses, func(a string) bool { return !p.current[a] })
	}
	for i, addresses := range folders {
		if r.new.roots[i].file || len(addresses) == 0 {
			continue
		}
		n := slices.IndexFunc(r.plans, func(p *plan) bool { return !p.used && fits(p, addresses) })
		if n < 0 {
			for _, address := range addresses {
				r.miss(r.new, "not-planned", typeOf(address), "", address, r.new.roots[i].name)
			}
			continue
		}
		r.plans[n].used = true
		r.new.roots[i].planned = true
	}
	for _, p := range r.plans {
		// Several old states can need a plan of the same new folder.
		if p.fits = p.used || slices.ContainsFunc(folders, func(addresses []string) bool { return fits(p, addresses) }); !p.fits {
			r.new.gaps["plan-mismatch"]++
		}
	}
}

// coverStates checks that the plans started from the old states: each old
// object is in the state of one plan, and no plan knows others.
func (r *review) coverStates() {
	matched := make(map[digest]string) // attributes that the new state has
	for i := range r.new.objects {
		n := &r.new.objects[i]
		matched[n.key] = n.filled
	}
	states := make([][]*object, len(r.old.roots))
	for i := range r.old.objects {
		o := &r.old.objects[i]
		states[o.root] = append(states[o.root], o)
	}
	covers := func(p *plan, o *object) *prior {
		key := instance(o.address, o.leftover)
		was := p.prior[key]
		none := digest{}
		if was == nil || was.claimed || o.key != none && !o.compatible(&was.identity) {
			return nil
		}
		// No plan of the old state leaves such an object as it is. A deposed
		// object has its own change, which can only remove it.
		if o.tainted && !p.acts[key] {
			return nil
		}
		// If only the old state has a value, a plan without it did not see
		// that state. The new one could have the same address and ID.
		if filled, ok := matched[o.key]; ok && o.key != none {
			has, blank := strings.Fields(filled), strings.Fields(was.blank)
			for _, name := range strings.Fields(o.filled) {
				if contains(blank, name) && !contains(has, name) {
					return nil
				}
			}
		}
		return was
	}
	for _, complete := range []bool{true, false} {
		for i, objects := range states {
			best, most := -1, 0
			for n, p := range r.plans {
				found := 0
				for _, o := range objects {
					if covers(p, o) != nil {
						found++
					}
				}
				if found > most {
					best, most = n, found
				}
			}
			if complete && most != len(objects) {
				continue
			}
			for _, o := range objects {
				if best >= 0 {
					if was := covers(r.plans[best], o); was != nil {
						was.claimed = true
						o.planned = r.plans[best].fits
						continue
					}
				}
				r.miss(r.old, "plan-other-state", o.typ, o.address, "", r.old.folder(o))
			}
			states[i] = nil
		}
	}
	for _, p := range r.plans {
		for _, was := range p.prior {
			if !was.claimed {
				r.old.gaps["plan-other-state"]++
			}
		}
	}
}

func (r *review) planned(c *planChange, p *plan, news *objectIndex) bool {
	g := group{class: fromPlan, typ: c.Type}
	before, rule := c.before(), ""
	id := c.identity(c.Type)
	if slices.ContainsFunc(news.all(id.key), func(j int32) bool { return id.compatible(&r.new.objects[j].identity) }) {
		rule = "still-imported"
	}
	p.record(c, false)
	found := func(g *group, after string) { r.find(g, before, after, "", 0, about{}) }
	if c.Previous != "" && c.Previous != c.Address {
		move := g
		move.code, move.effect = "planned-move", None
		found(&move, c.Address)
	}
	actions := slices.Clone(c.Change.Actions)
	slices.Sort(actions)
	switch strings.Join(actions, " ") {
	case "no-op", "read":
	case "delete":
		g.code, g.effect, g.rule = "planned-destroy", Destroy, rule
		if c.Deposed != "" {
			g.rule = "deposed"
		}
		found(&g, "")
	case "create delete":
		g.code, g.effect = "planned-replace", Replace
		names := firstNames(c.Change.Paths)
		if len(names) == 0 {
			found(&g, c.Address)
		}
		for _, name := range names {
			g.argument = publicArgument(name)
			found(&g, c.Address)
		}
	case "create":
		g.code, g.effect = "planned-create", Create
		found(&g, c.Address)
	case "forget", "create forget":
		g.code, g.effect = "planned-forget", None
		found(&g, "")
		if len(actions) == 2 {
			g.code, g.effect = "planned-create", Create
			found(&g, c.Address)
		}
	case "update":
		if stateOnly(c.Type, c.Change.Before, c.Change.After, c.Change.Unknown) {
			g.code, g.effect, g.rule = "planned-update", None, "state-only"
			if providerSettings[c.Type] == nil { // not proven for this type
				g.effect, g.rule = Update, "timeouts-only"
			}
			found(&g, c.Address)
			break
		}
		g.code, g.effect = "planned-update", Update
		found(&g, c.Address)
		cleared, reduced, ok := lost(c.Change.Before, c.Change.After, c.Change.Unknown)
		for _, name := range cleared {
			g.code, g.argument = "planned-argument", publicArgument(name)
			found(&g, c.Address)
		}
		for _, name := range reduced {
			g.code, g.argument = "planned-entries", publicArgument(name)
			found(&g, c.Address)
		}
		return ok
	default:
		return false
	}
	return true
}

func firstNames(paths []jsontext.Value) []string {
	var names []string
	for _, raw := range paths {
		var steps []jsontext.Value
		var name string
		if json.Unmarshal(raw, &steps) == nil && len(steps) != 0 && json.Unmarshal(steps[0], &name) == nil && !contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// stateOnly reports that a change is only about settings that no object has. State of older releases has
// an empty object as timeouts, and no value for some settings of the provider.
func stateOnly(typ string, before, after, unknown jsontext.Value) bool {
	var b, a, u map[string]jsontext.Value
	if json.Unmarshal(before, &b) != nil || json.Unmarshal(after, &a) != nil || a == nil || len(b) == 0 ||
		len(unknown) != 0 && json.Unmarshal(unknown, &u) != nil {
		return false
	}
	changed := false
	same := func(name string) bool {
		if bytes.Equal(b[name], a[name]) {
			return true
		}
		changed = true
		return name == "timeouts" || contains(providerSettings[typ], name) && empty(b[name]) && string(a[name]) == "false"
	}
	for name, value := range u {
		if name != "timeouts" && bytes.Contains(value, []byte("true")) {
			return false // known after the apply
		}
	}
	for name := range b {
		if !same(name) {
			return false
		}
	}
	for name := range a {
		if !same(name) {
			return false
		}
	}
	return changed
}

// lost compares the top level of a change: arguments that end up empty, and
// maps that lose entries.
func lost(before, after, unknown jsontext.Value) (cleared, reduced []string, ok bool) {
	decode := func(raw jsontext.Value) (values map[string]jsontext.Value, ok bool) {
		return values, json.Unmarshal(raw, &values) == nil && values != nil
	}
	b, okBefore := decode(before)
	a, okAfter := decode(after)
	u := map[string]jsontext.Value{}
	if len(unknown) != 0 && unknown.Kind() == jsontext.KindBeginObject {
		u, _ = decode(unknown)
	}
	if !okBefore || !okAfter {
		return nil, nil, false
	}
	for name, was := range b {
		now, pending := a[name], u[name]
		if empty(was) || len(pending) != 0 && pending.Kind() == jsontext.KindTrue {
			continue
		}
		if empty(now) {
			cleared = append(cleared, name)
			continue
		}
		old, isMap := decode(was)
		if next, stillMap := decode(now); isMap && stillMap {
			open, _ := decode(pending)
			for key := range old {
				if _, kept := next[key]; !kept && open[key] == nil {
					reduced = append(reduced, name)
					break
				}
			}
		}
	}
	slices.Sort(cleared)
	slices.Sort(reduced)
	return cleared, reduced, true
}

func empty(raw jsontext.Value) bool {
	switch strings.Join(strings.Fields(string(raw)), "") {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}
