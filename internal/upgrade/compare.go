// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"cmp"
	"context"
	"slices"
	"strings"
)

// Input names local files. Nothing else is read.
type Input struct {
	Old, New             []string // output folders
	OldStates, NewStates []string
	Outcomes             []string // of the new import
	Plan                 string
	Private              bool // keep addresses for the private report
}

type review struct {
	old, new *side
	reasons  map[string][]string // by type, from outcomes
	groups   map[group]*collected
	private  bool
	accepted int // changes that the new configuration declares itself
	versions map[Version]bool
}

// A group is what all resources of one finding share.
type group struct {
	planned                                                  bool
	code, side, effect, typ, newType, argument, rule, detail string
}

type collected struct {
	count, dependents int
	refs              []Reference
}

func (r *review) find(g group, oldAddress, newAddress, folder string, dependents int) {
	g.typ, g.newType = publicType(g.typ), publicType(g.newType)
	if g.newType == g.typ {
		g.newType = ""
	}
	c := r.groups[g]
	if c == nil {
		c = &collected{}
		r.groups[g] = c
	}
	c.count++
	c.dependents += dependents
	if r.private {
		c.refs = append(c.refs, Reference{Folder: folder, Old: oldAddress, New: newAddress})
	}
}

// Run reads the files and compares them. It returns an error only for wrong
// usage. Files that it cannot understand become gaps in the report.
func Run(ctx context.Context, in Input) (*Report, error) {
	r := &review{old: newSide("old"), new: newSide("new"), reasons: make(map[string][]string), groups: make(map[group]*collected),
		private: in.Private, versions: make(map[Version]bool)}
	for _, s := range []struct {
		*side
		folders, states []string
	}{{r.old, in.Old, in.OldStates}, {r.new, in.New, in.NewStates}} {
		for _, path := range s.folders {
			if err := s.addFolder(ctx, path); err != nil {
				return nil, err
			}
		}
		for _, path := range s.states {
			if err := s.addStateFile(ctx, path); err != nil {
				return nil, err
			}
		}
		if len(s.folders)+len(s.states) == 0 {
			s.gaps["not-supplied"]++
		}
		s.finish()
	}
	for _, path := range in.Outcomes {
		if err := r.addOutcome(path); err != nil {
			return nil, err
		}
	}
	news := index(r.new.objects)
	r.inspect(r.old)
	r.inspect(r.new)
	if len(in.New)+len(in.NewStates) != 0 {
		r.compare(news)
	}
	if in.Plan != "" {
		if err := r.readPlan(ctx, in.Plan, news); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r.report(in), nil
}

func (r *review) addOutcome(path string) error {
	o, err := readOutcome(path)
	if err != nil {
		return err
	}
	if o.Complete == nil {
		r.new.gaps["unreadable-outcome"]++
		return nil
	}
	if !*o.Complete {
		r.new.gaps["incomplete-import"]++
	}
	r.version("new", "terraformer", o.Terraformer)
	add := func(reasons []outcomeReason) {
		for _, reason := range reasons {
			if reason.Type != "" && slices.Contains(outcomeReasons, reason.Code) && !slices.Contains(r.reasons[reason.Type], reason.Code) {
				r.reasons[reason.Type] = append(r.reasons[reason.Type], reason.Code)
			}
		}
	}
	for _, scope := range o.Scopes {
		add(scope.Reasons)
		for _, service := range scope.Services {
			add(service.Reasons)
		}
	}
	return nil
}

// index groups the objects of a side by identity. The next one with the same
// key follows in the list of successors.
type objectIndex struct {
	first map[digest]int32
	next  []int32
}

func index(objects []object) objectIndex {
	x := objectIndex{make(map[digest]int32, len(objects)), make([]int32, len(objects))}
	for i := len(objects) - 1; i >= 0; i-- {
		x.next[i] = -1
		if o := &objects[i]; o.key != (digest{}) && !o.deposed {
			if first, ok := x.first[o.key]; ok {
				x.next[i] = first
			}
			x.first[o.key] = int32(i) //nolint:gosec // bounded by memory
		}
	}
	return x
}

func (x *objectIndex) all(key digest) []int32 {
	i, ok := x.first[key]
	if !ok || key == (digest{}) {
		return nil
	}
	var list []int32
	for ; i >= 0; i = x.next[i] {
		list = append(list, i)
	}
	return list
}

func (s *side) dependents(o *object) int { return s.references[place{o.root, o.base}] }

func (s *side) folder(o *object) string { return s.roots[o.root].name }

// inspect finds what one side shows without the other.
func (r *review) inspect(s *side) {
	x := index(s.objects)
	for i := range s.objects {
		o := &s.objects[i]
		found := func(code, effect string) {
			before, after := o.address, ""
			if s == r.new {
				before, after = after, before
			}
			r.find(group{code: code, side: s.name, effect: effect, typ: o.typ}, before, after, s.folder(o), s.dependents(o))
		}
		switch {
		case o.deposed && s == r.old:
			found("deposed", Destroy)
		case o.tainted && s == r.old:
			found("tainted", Replace)
		}
		if o.deposed {
			continue
		}
		if o.foreign && s == r.new {
			found("wrong-service", Destroy)
		}
		proven, possible := false, false
		for _, j := range x.all(o.key) {
			other := &s.objects[j]
			if int(j) == i || !o.compatible(&other.identity) {
				continue
			}
			if o.same(other) {
				proven = true
			} else if o.typ == other.typ && (o.opaque || o.root == other.root) {
				possible = true
			}
		}
		switch {
		case proven:
			found("duplicate-owner", Destroy)
		case possible:
			found("repeated-identity", Unknown)
		}
	}
}

const (
	unmatched = -1
	ambiguous = -2
)

// match finds the new object of each old one. It never guesses between two.
func (r *review) match(news objectIndex) []int32 {
	olds, matched := index(r.old.objects), make([]int32, len(r.old.objects))
	for i := range matched {
		matched[i] = unmatched
	}
	for key, first := range olds.first {
		candidates := news.all(key)
		if len(candidates) == 0 {
			continue
		}
		var group []int32
		for i := first; i >= 0; i = olds.next[i] {
			group = append(group, i)
		}
		claimed := make(map[int32]int32, len(candidates))
		only := func(o *object, accept func(j int32, n *object) bool) int32 {
			found := int32(unmatched)
			for _, j := range candidates {
				if n := &r.new.objects[j]; o.compatible(&n.identity) && accept(j, n) {
					if found != unmatched {
						return ambiguous
					}
					found = j
				}
			}
			return found
		}
		// Certain pairs first, so that a weak one cannot take their object.
		for _, accept := range []func(o, n *object) bool{
			func(o, n *object) bool { return o.typ == n.typ && o.address == n.address && r.sameFolder(o, n) },
			func(o, n *object) bool {
				return o.typ == n.typ && o.attributes == n.attributes && o.attributes != digest{}
			},
			func(o, n *object) bool { return o.typ == n.typ && o.address == n.address },
			func(o, n *object) bool { return o.same(n) },
		} {
			for _, i := range group {
				o := &r.old.objects[i]
				if matched[i] >= 0 {
					continue
				}
				if j := only(o, func(_ int32, n *object) bool { return accept(o, n) }); j >= 0 {
					if by, taken := claimed[j]; !taken || o.same(&r.old.objects[by]) {
						matched[i], claimed[j] = j, i
					}
				}
			}
		}
		for _, i := range group {
			o := &r.old.objects[i]
			if matched[i] >= 0 {
				continue
			}
			free := only(o, func(j int32, _ *object) bool { _, taken := claimed[j]; return !taken })
			open := 0
			for _, k := range group {
				if matched[k] == unmatched && r.old.objects[k].compatible(&o.identity) {
					open++
				}
			}
			switch {
			case only(o, func(int32, *object) bool { return true }) == unmatched:
			case free >= 0 && open == 1:
				matched[i], claimed[free] = free, i
			default:
				matched[i] = ambiguous
			}
		}
	}
	return matched
}

func (r *review) sameFolder(o, n *object) bool { return r.old.folder(o) == r.new.folder(n) }

// folders pairs each old folder with the new one that has most of its objects.
func (r *review) folders(matched []int32) []int32 {
	type pair struct{ old, new int32 }
	votes := make(map[pair]int)
	for i, j := range matched {
		if j >= 0 {
			votes[pair{r.old.objects[i].root, r.new.objects[j].root}]++
		}
	}
	pairs := make([]int32, len(r.old.roots))
	for i := range pairs {
		pairs[i] = -1
		best := 0
		for j := range r.new.roots {
			p := pair{int32(i), int32(j)} //nolint:gosec // bounded by the number of folders
			n := 2 * votes[p]
			if !r.old.roots[i].file && !r.new.roots[j].file && r.old.roots[i].name == r.new.roots[j].name {
				n++ // the same name decides a draw, or an empty folder
			}
			if n > best {
				best, pairs[i] = n, p.new
			}
		}
		if pairs[i] < 0 && len(r.old.roots) == 1 && len(r.new.roots) == 1 {
			pairs[i] = 0
		}
	}
	return pairs
}

func (r *review) compare(news objectIndex) {
	matched := r.match(news)
	pairs := r.folders(matched)
	r.matchTypes(matched)
	// The first old resource of an object stands for it. The others are
	// duplicates, which inspect reports.
	owner := make(map[int32]int32)
	for _, exact := range []bool{true, false} {
		for i, j := range matched {
			if j < 0 {
				continue
			}
			o, n := &r.old.objects[i], &r.new.objects[j]
			if _, taken := owner[j]; !taken && (!exact || o.typ == n.typ && o.address == n.address) {
				owner[j] = int32(i) //nolint:gosec // bounded by memory
			}
		}
	}
	for i, j := range matched {
		o := &r.old.objects[i]
		if o.deposed {
			continue
		}
		pair := pairs[o.root]
		// Another object at the old address is worse than a missing one.
		collision := false
		if pair >= 0 && o.key != (digest{}) && j != ambiguous {
			if at, ok := r.new.occupied[place{pair, o.address}]; ok && at != j {
				n := &r.new.objects[at]
				if collision = n.key != (digest{}) && !o.compatible(&n.identity); collision {
					r.single(o, n, group{code: "address-collision", effect: Replace})
				}
			}
		}
		switch {
		case j < 0 && (!collision || o.credential || o.foreign):
			r.compareAlone(o, j, pair)
		case j < 0:
		case owner[j] == int32(i): //nolint:gosec // bounded by memory
			r.comparePair(o, &r.new.objects[j], pair)
		case o.foreign:
			r.single(o, &r.new.objects[j], group{code: "wrong-service", effect: Destroy})
		}
	}
	if len(r.old.objects) == 0 {
		r.compareAddresses(pairs)
	}
}

// single reports an old resource, with the new one if there is one.
func (r *review) single(o, n *object, g group) {
	g.side, g.typ = "old", o.typ
	address := ""
	if n != nil {
		g.newType, address = n.typ, n.address
	}
	r.find(g, o.address, address, r.old.folder(o), r.old.dependents(o))
}

func (r *review) comparePair(o, n *object, pair int32) {
	detail := retirement(o.typ)
	switch {
	case o.foreign:
		r.single(o, n, group{code: "wrong-service", effect: Destroy})
	case o.typ != n.typ:
		r.single(o, n, group{code: "changed-type", effect: Replace, detail: detail})
	case pair >= 0 && n.root != pair:
		r.single(o, n, group{code: "changed-folder", effect: Destroy})
	case o.address != n.address:
		if to, ok := r.new.moved[place{n.root, o.address}]; ok && to == n.address {
			r.accepted++
			break
		}
		rule := ""
		if shared := r.new.roots[n.root].shared[n.base]; shared != "" && o.typ+"."+shared == o.base {
			rule = "shared-name"
		}
		r.single(o, n, group{code: "changed-address", effect: Replace, rule: rule})
	}
	before, _ := r.old.block(o.root, o.base)
	after, _ := r.new.block(n.root, n.base)
	r.compareArguments(o, before, after, n.address)
}

// compareAlone reports an old object that no new one matches by identity.
func (r *review) compareAlone(o *object, matched, pair int32) {
	if matched == ambiguous {
		r.new.gaps["ambiguous-identity"]++
		return
	}
	if detail := retirement(o.typ); detail != "" {
		r.single(o, nil, group{code: "removed-integration", effect: Destroy, detail: detail})
		return
	}
	// Without an ID on one side, only the address is left.
	if pair >= 0 {
		after, _ := r.new.block(pair, o.base)
		at, stated := r.new.occupied[place{pair, o.address}]
		if after != nil && (!stated || o.key == (digest{}) || r.new.objects[at].key == (digest{})) {
			before, _ := r.old.block(o.root, o.base)
			r.compareArguments(o, before, after, o.address)
			return
		}
		if r.new.removed[place{pair, o.base}] {
			r.accepted++
			return
		}
	}
	if o.foreign {
		r.single(o, nil, group{code: "wrong-service", effect: Destroy})
		return
	}
	for _, gap := range []string{"state-missing", "unreadable-state", "no-identity", "empty-folder"} {
		if r.new.gaps[gap] != 0 {
			r.single(o, nil, group{code: "address-missing", effect: Unknown})
			return
		}
	}
	rule := "unknown"
	switch reasons := r.reasons[o.typ]; {
	case o.credential:
		rule = "credential"
	case len(reasons) == 1:
		rule = reasons[0]
	case len(reasons) > 1:
		rule = "several"
	}
	r.single(o, nil, group{code: "omitted", effect: Destroy, rule: rule})
}

// compareAddresses is all that configuration without any old state allows.
func (r *review) compareAddresses(pairs []int32) {
	for key, i := range r.old.blocks {
		before := &r.old.resources[i]
		o := &object{address: key.address, base: key.address, typ: before.typ, root: key.root}
		if detail := retirement(o.typ); detail != "" {
			r.single(o, nil, group{code: "removed-integration", effect: Destroy, detail: detail})
			continue
		}
		var after *resourceBlock
		if pair := pairs[key.root]; pair >= 0 {
			after, _ = r.new.block(pair, key.address)
		}
		if after == nil {
			r.single(o, nil, group{code: "address-missing", effect: Unknown})
			continue
		}
		r.compareArguments(o, before, after, o.address)
	}
}

// matchTypes finds objects with a new type that no rule knows. It needs a
// generated ID that only one unmatched object on each side has, and types that
// the other side does not use.
func (r *review) matchTypes(matched []int32) {
	taken := make([]bool, len(r.new.objects))
	for _, j := range matched {
		if j >= 0 {
			taken[j] = true
		}
	}
	types := func(objects []object) map[string]bool {
		set := make(map[string]bool)
		for i := range objects {
			set[objects[i].typ] = true
		}
		return set
	}
	oldTypes, newTypes := types(r.old.objects), types(r.new.objects)
	provider := func(typ string) string { name, _, _ := strings.Cut(typ, "_"); return name }
	const several = -1
	free := make(map[digest]int32)
	add := func(set map[digest]int32, raw digest, i int) {
		if _, repeated := set[raw]; repeated {
			i = several
		}
		set[raw] = int32(i) //nolint:gosec // bounded by memory
	}
	for j := range r.new.objects {
		if n := &r.new.objects[j]; !taken[j] && n.opaque && !n.deposed && !oldTypes[n.typ] {
			add(free, n.raw, j)
		}
	}
	lost := make(map[digest]int32)
	for i := range r.old.objects {
		if o := &r.old.objects[i]; matched[i] == unmatched && o.opaque && !o.deposed && !newTypes[o.typ] {
			add(lost, o.raw, i)
		}
	}
	for raw, i := range lost {
		if j, ok := free[raw]; ok && i != several && j != several && provider(r.old.objects[i].typ) == provider(r.new.objects[j].typ) {
			matched[i] = j
		}
	}
}

func (r *review) compareArguments(o *object, before, after *resourceBlock, address string) {
	if after == nil {
		return // counted as missing configuration
	}
	found := func(g group) {
		g.side, g.typ, g.newType = "old", o.typ, after.typ
		g.argument = publicArgument(g.argument)
		r.find(g, o.address, address, r.old.roots[o.root].name, 0)
	}
	has := func(list []string, name string) bool { return slices.Contains(list, name) }
	covered := func(name string) bool {
		return after.ignoreAll || has(after.args, name) || has(after.open, name) || has(after.ignored, name)
	}
	reported := make(map[string]bool)
	if before != nil {
		for _, name := range before.args {
			if reported[name] || covered(name) || watched(o.typ, name) != nil && o.keys[name] != nil {
				continue
			}
			reported[name] = true
			g := group{code: "argument-removed", effect: Unknown, argument: name}
			if clearedArgument(o.typ, name) {
				g.rule = "credential"
			} else if rule := watched(o.typ, name); rule != nil {
				g.effect, g.detail = None, rule.guide
			}
			found(g)
		}
		for _, name := range after.args {
			if !reported[name] && !has(before.args, name) && !has(before.open, name) {
				reported[name] = true
				found(group{code: "argument-added", effect: Unknown, argument: name})
			}
		}
	}
	for _, name := range watchedMaps[o.typ] {
		rule := watched(o.typ, name)
		if len(o.keys[name]) == 0 || o.typ != after.typ || after.ignoreAll || has(after.ignored, name) || has(after.open, name) {
			continue
		}
		if !has(after.args, name) {
			found(group{code: "argument-removed", effect: None, argument: name, detail: rule.guide})
			continue
		}
		if slices.ContainsFunc(o.keys[name], func(key string) bool { return !has(after.keys[name], key) }) {
			found(group{code: "entries-removed", effect: Update, argument: name, detail: rule.guide})
		}
	}
}

func (r *review) version(side, tool, text string) {
	if text = publicVersion(text); text != "" {
		r.versions[Version{Side: side, Tool: tool, Version: text}] = true
	}
}

func compareVersions(a, b Version) int {
	return cmp.Or(-cmp.Compare(a.Side, b.Side), cmp.Compare(a.Tool, b.Tool), cmp.Compare(a.Version, b.Version))
}
