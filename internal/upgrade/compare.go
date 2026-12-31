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
	Plans                []string // one for each new folder
	Private              bool     // keep addresses for the private report
}

type review struct {
	old, new *side
	plans    []*plan
	reasons  map[string][]string // by kind, from outcomes
	groups   map[group]*collected
	private  bool
	accepted int // changes that the new configuration declares itself
	unequal  int // matched resources with other attributes
	versions map[Version]bool
	kin      map[place]int32 // new blocks by kind and name, -1 if several
}

// A class keeps what a plan proves, what files suggest, what files cannot
// compare and what is missing apart.
type class uint8

const (
	fromFiles class = iota
	fromPlan
	notCompared
	notSupplied
)

// A group is what all resources of one finding share.
type group struct {
	class
	code, side, effect, typ, newType, argument, path, rule, possible, detail string
}

type collected struct {
	count, dependents int
	refs              []Reference
	// What the finding is about, to see later if a plan covers it.
	objects []*object
	folders []*root
}

// about says what a finding is about: an old object, or else a new folder.
type about struct {
	object *object
	folder *root
}

func (r *review) find(g *group, oldAddress, newAddress, folder string, dependents int, what about) {
	key := *g
	g = &key
	hidden := g.newType != "" && publicType(g.newType) == ""
	g.typ, g.newType = publicType(g.typ), publicType(g.newType)
	if hidden || g.typ == "" {
		g.argument, g.path, g.detail = "", "", "" // a private provider can name them after anything
	}
	if g.newType == g.typ {
		g.newType = ""
	}
	c := r.groups[key]
	if c == nil {
		c = &collected{}
		r.groups[key] = c
	}
	c.count++
	c.dependents += dependents
	switch {
	case what.object != nil:
		c.objects = append(c.objects, what.object)
	case what.folder != nil:
		c.folders = append(c.folders, what.folder)
	}
	if r.private {
		c.refs = append(c.refs, Reference{Folder: folder, Old: oldAddress, New: newAddress})
	}
}

// unplanned counts the resources of a finding that no plan covers.
func (c *collected) unplanned() int {
	n := c.count
	for _, o := range c.objects {
		if o.planned {
			n--
		}
	}
	for _, folder := range c.folders {
		if folder.planned {
			n--
		}
	}
	return n
}

// miss counts missing evidence for one resource.
func (r *review) miss(s *side, code, typ, oldAddress, newAddress, folder string) {
	s.gaps[code]++
	r.find(&group{class: notSupplied, code: code, side: s.name, typ: typ}, oldAddress, newAddress, folder, 0, about{})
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
	r.inspect(r.new)
	if len(in.New)+len(in.NewStates) != 0 {
		r.compare(news)
	}
	r.inspect(r.old)
	r.kin = nil
	r.old.release()
	r.new.release()
	if err := r.readPlans(ctx, in, news); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r.report(), nil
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
	if o.incomplete() {
		r.new.gaps["incomplete-import"]++
	}
	r.version("new", "terraformer", o.Terraformer)
	add := func(reasons []outcomeReason) {
		for _, reason := range reasons {
			// The new import can give an object another type.
			if kind := kindOf(reason.Type); kind != "" && contains(outcomeReasons, reason.Code) && !contains(r.reasons[kind], reason.Code) {
				r.reasons[kind] = append(r.reasons[kind], reason.Code)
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
		rule := ""
		found := func(code, effect string) {
			before, after, what := o.address, "", about{object: o}
			if s == r.new {
				before, after, what = after, before, about{folder: &s.roots[o.root]}
			}
			r.find(&group{code: code, side: s.name, effect: effect, typ: o.typ, rule: rule}, before, after, s.folder(o), s.dependents(o), what)
		}
		switch {
		case o.deposed && s == r.old:
			found("deposed", Destroy)
		case o.tainted && s == r.old:
			found("tainted", Replace)
		}
		if o.deposed || o.forgotten {
			continue
		}
		if o.foreign && s == r.new {
			found("wrong-service", Destroy)
		}
		proven, possible := false, false
		right, wrong := 0, 0 // others that have the right type, or not
		for _, j := range x.all(o.key) {
			other := &s.objects[j]
			if int(j) == i || other.forgotten || !o.compatible(&other.identity) {
				continue
			}
			if o.same(other) {
				proven = true
				if other.foreign {
					wrong++
				} else {
					right++
				}
			} else if o.typ == other.typ && (o.opaque || o.root == other.root || o.attributes == other.attributes) {
				possible = true
			}
		}
		switch {
		case proven:
			if o.foreign {
				rule = "wrong-service"
			} else if right == 0 && wrong != 0 {
				rule = "keep"
			}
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
			func(o, n *object) bool { return o.sameARN(&n.identity) },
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
	r.matchARNs(matched)
	return matched
}

// matchARNs finds objects whose ID has another form in the new output. It needs
// a type that the provider identifies by its ARN, and an ARN that only one
// unmatched resource of a kind has on each side.
func (r *review) matchARNs(matched []int32) {
	type key struct {
		arn  digest
		kind string
	}
	const several = -1
	add := func(set map[key]int32, o *object, i int) {
		if o.arn == (digest{}) || o.deposed || !arns().identity[o.typ] {
			return
		}
		k := key{o.arn, kindOf(o.typ)}
		if _, repeated := set[k]; repeated {
			i = several
		}
		set[k] = int32(i)
	}
	lost := make(map[key]int32)
	for i := range matched {
		if matched[i] == unmatched {
			add(lost, &r.old.objects[i], i)
		}
	}
	if len(lost) == 0 {
		return
	}
	taken := make(map[int32]bool)
	for _, j := range matched {
		taken[j] = true
	}
	free := make(map[key]int32)
	for j := range r.new.objects {
		if !taken[int32(j)] {
			add(free, &r.new.objects[j], j)
		}
	}
	for k, i := range lost {
		if j, ok := free[k]; ok && i != several && j != several {
			matched[i] = j
		}
	}
}

// deleted reports a removed block that does not keep the object.
func (r *review) deleted(o *object, pair int32) bool {
	at := r.new.configuration(pair)
	if at < 0 {
		return false
	}
	keep, ok := r.new.removed[place{at, o.base}]
	return ok && !keep
}

// sharesName reports a name that several objects have, or that name with the
// number that 0.21.0 and earlier added.
func sharesName(name, shared string) bool {
	number, ok := strings.CutPrefix(name, shared)
	return ok && (number == "" || number[0] == '_' && len(number) > 1 && strings.Trim(number[1:], "0123456789") == "")
}

// sameLevel compares folder names. The two flags can name different levels of
// the same tree.
func sameLevel(a, b string) bool {
	return a == b || strings.HasSuffix(a, "/"+b) || strings.HasSuffix(b, "/"+a)
}

func (r *review) sameFolder(o, n *object) bool { return r.old.folder(o) == r.new.folder(n) }

// folders pairs each old folder with the new one that has most of its objects,
// and the other way around.
func (r *review) folders(matched []int32) (pairs, homes []int32, tied map[[2]int32]bool) {
	type pair struct{ old, new int32 }
	votes := make(map[pair]int)
	tied = make(map[[2]int32]bool)
	for i, j := range matched {
		if j < 0 {
			continue
		}
		o, n := &r.old.objects[i], &r.new.objects[j]
		// An object that moved to another service says nothing about folders.
		if o.typ != n.typ || o.foreign || n.foreign {
			continue
		}
		votes[pair{o.root, n.root}] += 2
		if o.proves(n) {
			tied[[2]int32{o.root, n.root}] = true
		}
	}
	for i := range r.old.roots {
		for j := range r.new.roots {
			if a, b := &r.old.roots[i], &r.new.roots[j]; !a.file && !b.file && a.name == b.name {
				votes[pair{int32(i), int32(j)}]++ // decides a draw, or an empty folder
			}
		}
	}
	best := func(from, to int, votes func(a, b int32) int) []int32 {
		list := make([]int32, from)
		for a := range list {
			list[a] = -1
			most := 0
			for b := range to {
				if n := votes(int32(a), int32(b)); n > most {
					most, list[a] = n, int32(b)
				}
			}
			if list[a] < 0 && from == 1 && to == 1 {
				list[a] = 0
			}
		}
		return list
	}
	return best(len(r.old.roots), len(r.new.roots), func(a, b int32) int { return votes[pair{a, b}] }),
		best(len(r.new.roots), len(r.old.roots), func(a, b int32) int { return votes[pair{b, a}] }), tied
}

func (r *review) compare(news objectIndex) {
	matched := r.match(news)
	pairs, homes, tied := r.folders(matched)
	r.matchTypes(matched)
	// The first old resource of an object stands for it. The others are
	// duplicates, which inspect reports.
	owner := make(map[int32]int32)
	reported := make(map[int32]bool) // new objects that a finding or a gap covers
	taken := make(map[place]bool)    // new blocks that an old resource has by address
	for i := range r.old.objects {
		o := &r.old.objects[i]
		if at := r.new.configuration(pairs[o.root]); at >= 0 {
			o.forgotten = r.new.removed[place{at, o.base}]
		}
	}
	for pass := range 4 {
		for i, j := range matched {
			if j < 0 {
				continue
			}
			o, n := &r.old.objects[i], &r.new.objects[j]
			reported[j] = true
			if _, taken := owner[j]; taken || pass < 3 && o.forgotten || pass < 2 && o.foreign ||
				pass == 0 && (o.typ != n.typ || o.address != n.address) {
				continue
			}
			owner[j] = int32(i)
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
		if pair >= 0 && o.key != (digest{}) && j != ambiguous && (j < 0 || !r.declaresMove(o, &r.new.objects[j])) {
			if at, ok := r.new.at(pair, o.address); ok && at != j {
				n := &r.new.objects[at]
				if collision = n.key != (digest{}) && !o.compatible(&n.identity); collision {
					r.single(o, n, &group{code: "address-collision", effect: Replace})
					reported[at] = true
				}
			}
		}
		switch {
		case j < 0 && (!collision || o.credential || o.foreign):
			r.compareAlone(o, j, pair, taken)
		case j < 0:
		case r.deleted(o, pair):
			r.single(o, nil, &group{code: "removed-block", effect: Destroy})
			if owner[j] == int32(i) {
				delete(reported, j)
			}
		case o.forgotten && owner[j] != int32(i):
			r.accepted++
		case o.forgotten && o.foreign:
			r.accepted++
			delete(reported, j) // no old resource manages the real one yet
		case owner[j] == int32(i):
			r.comparePair(o, &r.new.objects[j], pair, homes, tied)
		case o.foreign:
			r.single(o, &r.new.objects[j], &group{code: "wrong-service", effect: Destroy})
		}
	}
	r.compareAddresses(pairs, taken)
	r.countOwners(matched)
	r.compareImports(matched, homes)
	missing := make(map[string]bool) // types whose old state is missing
	for _, key := range slices.Concat(r.old.stateless, r.old.unclear) {
		if r.old.roots[key.root].unsure {
			missing[r.old.resources[r.old.blocks[key]].typ] = true
		}
	}
	for i, j := range matched {
		if j != ambiguous {
			continue
		}
		for _, n := range news.all(r.old.objects[i].key) {
			reported[n] = true // counted as ambiguous-identity
		}
	}
	r.reportNew(reported, taken, homes, missing)
}

// declaresMove reports that moved blocks lead from an old address to the new one.
func (r *review) declaresMove(o, n *object) bool {
	if o.address == n.address {
		return false
	}
	at := n.root
	if after, _ := r.new.block(n.root, n.base); after != nil {
		at = after.root
	}
	to, ok := r.new.follow(at, o.address)
	return ok && to == n.address
}

// countOwners reports new resources for which the old states have several. The
// new configuration has only one address, so the others would be deleted.
func (r *review) countOwners(matched []int32) {
	type owners struct {
		first   int32
		more    bool
		foreign bool // one belongs to another service
		rule    string
	}
	found := make(map[int32]owners)
	for i, j := range matched {
		if j < 0 {
			continue
		}
		o, n := &r.old.objects[i], &r.new.objects[j]
		if o.forgotten || !o.proves(n) {
			continue // repeated-identity covers what is not proven
		}
		known, ok := found[j]
		if !ok {
			found[j] = owners{first: int32(i), foreign: o.foreign}
			continue
		}
		known.more, known.foreign = true, known.foreign || o.foreign
		if r.old.objects[known.first].root != o.root {
			known.rule = "other-state"
		}
		found[j] = known
	}
	for j, known := range found {
		if known.more {
			if known.foreign { // which one to keep matters more
				known.rule = "wrong-service"
			}
			n := &r.new.objects[j]
			r.find(&group{code: "several-owners", side: "new", effect: Destroy, typ: n.typ, rule: known.rule},
				"", n.address, r.new.folder(n), r.new.dependents(n), about{folder: &r.new.roots[n.root]})
		}
	}
}

// compareImports looks at the IDs of import blocks in the new configuration.
func (r *review) compareImports(matched, homes []int32) {
	pairs := make(map[int32]int32, len(r.new.imports)) // new objects with an import block
	for at, ids := range r.new.imports {
		typ := typeOf(at.address)
		if block, _ := r.new.block(at.root, base(at.address)); block != nil {
			typ = block.typ
		}
		what, folder := about{folder: &r.new.roots[at.root]}, r.new.roots[at.root].name
		j, stated := r.new.at(at.root, at.address)
		if stated {
			if pairs[j] = unmatched; r.new.objects[j].hashes[0] != 0 && !slices.Contains(ids, r.new.objects[j].hashes[0]) {
				r.find(&group{class: notCompared, code: "import-id-form", side: "new", typ: typ}, "", at.address, folder, 0, what)
			}
		}
		home := homes[at.root]
		if home < 0 {
			continue
		}
		was := r.old.imports[place{home, at.address}]
		if was == nil || was[0] == ids[0] {
			continue
		}
		g := group{code: "changed-import-id", side: "new", effect: Unknown, typ: typ}
		if i, ok := r.old.at(home, at.address); ok && stated {
			o, n := &r.old.objects[i], &r.new.objects[j]
			if matched[i] == j && o.proves(n) {
				g.rule, g.effect = "same-object", None
			} else if o.key != (digest{}) && n.key != (digest{}) && !o.compatible(&n.identity) {
				g.rule = "other-object"
			}
		}
		r.find(&g, at.address, at.address, folder, 0, what)
	}
}

// typeOf returns the resource type in an address.
func typeOf(address string) string {
	parts := strings.Split(base(address), ".")
	return parts[max(0, len(parts)-2)]
}

// base removes the index of an instance. The index of a module stays.
func base(address string) string {
	if !strings.HasSuffix(address, "]") {
		return address
	}
	start, quoted := len(address), false
	for i := 0; i < len(address); i++ {
		switch address[i] {
		case '\\':
			i++
		case '"':
			quoted = !quoted
		case '[':
			if !quoted {
				start = i
			}
		}
	}
	return address[:start]
}

// reportNew reports what no old resource stands for. An older release may have
// missed it, and Terraform would create it again.
func (r *review) reportNew(reported map[int32]bool, taken map[place]bool, homes []int32, missing map[string]bool) {
	unread := r.old.gaps["empty-folder"]+r.old.gaps["unreadable-folder"] != 0
	unsure := slices.ContainsFunc(r.old.roots, func(from root) bool { return from.unsure })
	report := func(typ string, from int32, at place, address, folder string, dependents int) {
		if r.new.imports[place{at.root, address}] != nil {
			r.accepted++
			return
		}
		g := group{code: "new-object", side: "new", effect: Create, typ: typ}
		home := homes[from]
		if unread || missing[typ] || home < 0 && unsure || home >= 0 && r.old.roots[home].unsure {
			g.code, g.effect = "new-address", Unknown // it can have had another address
		}
		r.find(&g, "", address, folder, dependents, about{folder: &r.new.roots[at.root]})
	}
	for j := range r.new.objects {
		n := &r.new.objects[j]
		if reported[int32(j)] || n.deposed {
			continue
		}
		at := place{n.root, n.base}
		if block, _ := r.new.block(n.root, n.base); block != nil {
			at.root = block.root
		}
		if !taken[at] {
			report(n.typ, n.root, at, n.address, r.new.folder(n), r.new.dependents(n))
		}
	}
	for _, at := range r.new.stateless {
		if !taken[at] {
			report(r.new.resources[r.new.blocks[at]].typ, at.root, at, at.address, r.new.roots[at.root].name, 0)
		}
	}
}

// single reports an old resource, with the new one if there is one.
func (r *review) single(o, n *object, g *group) {
	g.side, g.typ = "old", o.typ
	address := ""
	if n != nil {
		g.newType, address = n.typ, n.address
	}
	r.find(g, o.address, address, r.old.folder(o), r.old.dependents(o), about{object: o})
}

func (r *review) comparePair(o, n *object, pair int32, homes []int32, tied map[[2]int32]bool) {
	detail := retirement(o.typ)
	before, _ := r.old.block(o.root, o.base)
	after, _ := r.new.block(n.root, n.base)
	at := n.root // of the configuration
	if after != nil {
		at = after.root
	}
	if o.typ == n.typ && o.attributes != n.attributes {
		r.unequal++
	}
	proven := o.proves(n)
	to, ends := r.new.follow(at, o.address)
	elsewhere := pair >= 0 && n.root != pair || homes[n.root] != o.root
	switch {
	case o.forgotten && r.new.imports[place{at, n.address}] != nil: // forgotten at the old address and imported at the new one
		r.accepted++
	case o.foreign:
		r.single(o, n, &group{code: "wrong-service", effect: Destroy})
	case o.typ != n.typ && !elsewhere && ends && to == n.address:
		r.accepted++ // Terraform refuses it if the provider does not support the move.
	case o.typ != n.typ:
		g := group{code: "changed-type", effect: Replace, detail: detail}
		if nameOf(o.typ) == nameOf(n.typ) {
			g.rule = "renamed"
		}
		r.single(o, n, &g)
	case elsewhere:
		r.single(o, n, &group{code: "changed-folder", effect: Destroy})
	case o.address != n.address:
		if ends && to == n.address {
			r.accepted++
			break
		}
		if !ends {
			r.single(o, n, &group{class: notCompared, code: "unclear-move"})
			break
		}
		g := group{code: "changed-address", effect: Replace}
		if shared := r.new.roots[at].shared[n.base]; shared != "" && sharesName(o.base, o.typ+"."+shared) {
			g.rule = "shared-name"
		} else if withoutModule(o.address) == withoutModule(n.address) {
			g.rule = "module"
		}
		if !proven {
			g.code = "possible-move"
		}
		r.single(o, n, &g)
	case !proven && before != nil && after != nil && !tied[[2]int32{o.root, n.root}] &&
		!sameLevel(r.old.roots[before.root].name, r.new.roots[after.root].name):
		// Another folder can be another region or account.
		r.single(o, n, &group{code: "possible-move", effect: Replace})
	}
	if o.typ == n.typ && o.raw != n.raw {
		r.single(o, n, &group{code: "changed-id", effect: Unknown})
	}
	if !o.foreign {
		r.compareProviders(o, n, after)
	}
	r.compareArguments(o, before, after, n.address)
}

// withoutModule leaves the type, name and index of an address.
func withoutModule(address string) string {
	for strings.HasPrefix(address, "module.") {
		end := strings.IndexAny(address[len("module."):], ".[")
		if end < 0 {
			return address
		}
		rest := address[len("module.")+end:]
		if rest[0] == '[' {
			closed := strings.Index(rest, "].")
			if closed < 0 {
				return address
			}
			rest = rest[closed+1:]
		}
		address = rest[1:]
	}
	return address
}

// compareAlone reports an old object that no new one matches by identity. Each
// way out of it leaves a finding, a gap or a declared change.
func (r *review) compareAlone(o *object, matched, pair int32, taken map[place]bool) {
	if matched == ambiguous {
		r.miss(r.new, "ambiguous-identity", o.typ, o.address, "", r.old.folder(o))
		return
	}
	if at := r.new.configuration(pair); at >= 0 {
		if keep, ok := r.new.removed[place{at, o.base}]; ok && keep {
			r.accepted++
			return
		} else if ok {
			r.single(o, nil, &group{code: "removed-block", effect: Destroy})
			return
		}
	}
	if detail := retirement(o.typ); detail != "" {
		r.single(o, nil, &group{code: "removed-integration", effect: Destroy, detail: detail})
		return
	}
	// Without an ID on one side, only the address is left.
	if pair >= 0 {
		address := r.movedAddress(pair, o)
		after, _ := r.new.block(pair, base(address))
		at, stated := r.new.at(pair, address)
		if after != nil && (!stated || o.key == (digest{}) || r.new.objects[at].key == (digest{})) {
			r.miss(r.new, "address-only", o.typ, o.address, address, r.old.folder(o))
			taken[place{after.root, base(address)}] = true
			before, _ := r.old.block(o.root, o.base)
			if address != o.address {
				r.accepted++
			}
			r.compareArguments(o, before, after, address)
			return
		}
	}
	if o.foreign {
		r.single(o, nil, &group{code: "wrong-service", effect: Destroy})
		return
	}
	for _, gap := range []string{"state-missing", "unreadable-state", "no-identity", "empty-folder"} {
		if r.new.gaps[gap] != 0 {
			r.single(o, nil, &group{code: "address-missing", effect: Unknown})
			return
		}
	}
	g := group{code: "omitted", effect: Destroy, rule: "unknown"}
	switch reasons := r.reasons[kindOf(o.typ)]; {
	case o.credential:
		g.rule = "credential"
	case len(reasons) == 1:
		g.possible = reasons[0]
	case len(reasons) > 1:
		g.possible = "several"
	}
	r.single(o, nil, &g)
}

// configuration returns the folder that belongs to a root. For a separate state
// file that is certain only if there is a single folder.
func (s *side) configuration(at int32) int32 {
	if at < 0 || !s.roots[at].file {
		return at
	}
	found := int32(-1)
	for i := range s.roots {
		if !s.roots[i].file {
			if found >= 0 {
				return -1
			}
			found = int32(i)
		}
	}
	return found
}

// compareAddresses is all that old configuration without a state allows.
func (r *review) compareAddresses(pairs []int32, taken map[place]bool) {
	for _, key := range slices.Concat(r.old.stateless, r.old.unclear) {
		before := &r.old.resources[r.old.blocks[key]]
		o := &object{address: key.address, base: key.address, typ: before.typ, root: key.root}
		if detail := retirement(o.typ); detail != "" {
			r.single(o, nil, &group{code: "removed-integration", effect: Destroy, detail: detail})
			continue
		}
		var after *resourceBlock
		address := key.address
		if pair := pairs[key.root]; pair >= 0 {
			address = r.movedAddress(pair, o)
			if after, _ = r.new.block(pair, address); after == nil {
				if after = r.renamed(pair, before); after != nil {
					address = after.typ + "." + after.name
					r.single(o, &object{address: address, typ: after.typ}, &group{code: "changed-type", effect: Unknown, rule: "same-name"})
				}
			} else if address != key.address {
				r.accepted++
			}
		}
		if after == nil {
			r.single(o, nil, &group{code: "address-missing", effect: Unknown})
			continue
		}
		taken[place{after.root, address}] = true
		r.miss(r.new, "address-only", o.typ, o.address, address, r.old.folder(o))
		r.compareArguments(o, before, after, address)
	}
}

// movedAddress is the address of an old object after the moved blocks. Without
// an ID, nothing else can tell.
func (r *review) movedAddress(pair int32, o *object) string {
	to, ok := r.new.follow(pair, o.address)
	if !ok {
		r.single(o, nil, &group{class: notCompared, code: "unclear-move"})
		return o.address
	}
	return to
}

// renamed finds the block with the same name and another name of the same type.
// Only state can prove that both are one object.
func (r *review) renamed(pair int32, before *resourceBlock) *resourceBlock {
	if r.kin == nil {
		r.kin = make(map[place]int32, len(r.new.resources))
		for i := range r.new.resources {
			b := &r.new.resources[i]
			key := place{b.root, kindOf(b.typ) + "." + b.name}
			if _, repeated := r.kin[key]; repeated {
				r.kin[key] = -1
			} else {
				r.kin[key] = int32(i)
			}
		}
	}
	if i, ok := r.kin[place{pair, kindOf(before.typ) + "." + before.name}]; ok && i >= 0 {
		return &r.new.resources[i]
	}
	return nil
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
		set[raw] = int32(i)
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
	found := func(g *group) {
		g.side, g.typ, g.newType = "old", o.typ, after.typ
		if name, _, nested := strings.Cut(g.argument, "."); nested {
			g.argument, g.path = name, publicPath(g.argument)
		}
		g.argument = publicArgument(g.argument)
		r.find(g, o.address, address, r.old.roots[o.root].name, 0, about{object: o})
	}
	if nameOf(o.typ) != nameOf(after.typ) {
		if !after.ignoreAll && !o.foreign {
			found(&group{class: notCompared, code: "other-type"}) // not even the names mean the same
		}
		return
	}
	has := contains
	covered := func(name string) bool {
		return after.ignoreAll || after.has(name) || has(after.open, name) || has(after.ignored, name)
	}
	if before != nil {
		for i := range before.args {
			name := before.args[i].name
			if covered(name) || watched(o.typ, name) != nil && o.keys[name] != nil {
				continue
			}
			g := group{code: "argument-removed", effect: Unknown, argument: name}
			if rule := watched(o.typ, name); rule != nil {
				g.effect, g.detail = None, rule.guide
			}
			if clearedArgument(o.typ, name) {
				g.rule = "credential"
			} else if g.rule = leftOut(o.typ, name, before); g.rule != "" {
				g.effect = None
			} else if r.replaces(after, name, true) {
				g.rule, g.effect = "forces-replacement", Replace
			}
			found(&g)
		}
		for i := range after.args {
			if name := after.args[i].name; !before.has(name) && !has(before.open, name) {
				found(&group{code: "argument-added", effect: Unknown, argument: name})
			}
		}
	}
	told := "" // the watched map that a finding covers already
	for _, name := range watchedMaps[o.typ] {
		rule := watched(o.typ, name)
		if len(o.keys[name]) == 0 || o.typ != after.typ || after.ignoreAll || has(after.ignored, name) || has(after.open, name) {
			continue
		}
		if !after.has(name) {
			g := group{code: "argument-removed", effect: None, argument: name, detail: rule.guide}
			if clearedArgument(o.typ, name) {
				g.rule = "credential"
			}
			found(&g)
			continue
		}
		if slices.ContainsFunc(o.keys[name], func(key string) bool { return !has(after.keys[name], key) }) {
			found(&group{code: "entries-removed", effect: Update, argument: name, detail: rule.guide})
			told = name
		}
	}
	if before != nil && !after.ignoreAll {
		r.compareValues(before, after, told, found)
	}
}

// compareValues looks for arguments that both configurations have with another
// value. Two literal texts, or references that state resolves, are proof.
func (r *review) compareValues(before, after *resourceBlock, told string, found func(*group)) {
	if before.json != after.json {
		if len(before.args)+len(after.args) != 0 {
			found(&group{class: notCompared, code: "other-syntax"})
		}
		return
	}
	was, now := r.old.resolve(before.root), r.new.resolve(after.root)
	var walk func(path string, old, next []value)
	walk = func(path string, old, next []value) {
		for i := range old {
			a := &old[i]
			at, b := path+a.name, find(next, a.name)
			if path == "" && (b == nil || a.name == told || contains(after.ignored, a.name)) {
				continue // reported by its name alone, or without an effect
			}
			if b == nil {
				g := group{code: "argument-removed", effect: Unknown, argument: at}
				if credentialPath(before.typ, at) {
					g.rule = "credential"
				} else if r.replaces(after, at, true) {
					g.rule, g.effect = "forces-replacement", Replace
				}
				found(&g)
				continue
			}
			x, sureX := a.total(was)
			y, sureY := b.total(now)
			sure := max(sureX, sureY)
			if sure != uncertain && x.exact == y.exact {
				continue
			}
			inner, single := a.block()
			if other, ok := b.block(); ok && single {
				walk(at+".", inner, other)
				continue
			}
			switch {
			case sure != certain:
				found(&group{class: notCompared, code: "expression", argument: at})
			case credentialPath(before.typ, at) || credentialPath(after.typ, at):
				found(&group{class: notCompared, code: "credential-value", argument: at})
			case x.loose == y.loose:
				found(&group{class: notCompared, code: "form-only", argument: at})
			case r.replaces(after, at, false):
				found(&group{code: "changed-value", effect: Replace, argument: at, rule: "forces-replacement"})
			default:
				found(&group{code: "changed-value", effect: Unknown, argument: at})
			}
		}
		for i := range next {
			if name := next[i].name; path != "" && find(old, name) == nil {
				found(&group{code: "argument-added", effect: Unknown, argument: path + name})
			}
		}
	}
	walk("", before.args, after.args)
}

// replaces reports that the provider version of the new configuration replaces
// an object if an argument changes, or if it is removed.
func (r *review) replaces(after *resourceBlock, path string, removed bool) bool {
	return replaces(after.typ, path, r.new.required[place{after.root, after.local()}].version, removed)
}

// local returns the local name of the provider of a resource.
func (r *resourceBlock) local() string {
	name, _, _ := strings.Cut(r.provider, ".")
	if name == "" {
		name, _, _ = strings.Cut(r.typ, "_")
	}
	return name
}

// compareProviders compares what the old state says with the new configuration.
func (r *review) compareProviders(o, n *object, after *resourceBlock) {
	source, alias, known := stateProvider(o.provider)
	next, nextAlias, nextKnown := stateProvider(n.provider)
	if after != nil {
		if p, ok := r.new.required[place{after.root, after.local()}]; ok {
			next, nextKnown = fullSource(p.source), p.source != ""
		}
		_, nextAlias, _ = strings.Cut(after.provider, ".")
	}
	switch {
	case !known && !nextKnown && o.provider == n.provider:
	case !known || !nextKnown:
		r.single(o, n, &group{class: notCompared, code: "provider-unclear"})
	case source != next:
		r.single(o, n, &group{code: "changed-provider-source", effect: Unknown})
	case alias != nextAlias:
		r.single(o, n, &group{code: "changed-provider-alias", effect: Unknown})
	}
}

// stateProvider reads the provider of a resource in state, for example
// module.a.provider["registry.terraform.io/hashicorp/aws"].west.
func stateProvider(text string) (source, alias string, ok bool) {
	_, rest, found := strings.Cut(text, `provider["`)
	source, rest, closed := strings.Cut(rest, `"]`)
	if !found || !closed || strings.Contains(source, "/-/") { // from before Terraform 0.13
		return "", "", false
	}
	return fullSource(source), strings.TrimPrefix(rest, "."), true
}

// fullSource leaves out the default registry. Terraform and OpenTofu have
// different ones for the same providers.
func fullSource(source string) string {
	source = strings.ToLower(source)
	source = strings.TrimPrefix(strings.TrimPrefix(source, "registry.terraform.io/"), "registry.opentofu.org/")
	if source != "" && !strings.Contains(source, "/") {
		source = "hashicorp/" + source
	}
	return source
}

func (r *review) version(side, tool, text string) {
	if text = publicVersion(text); text != "" {
		r.versions[Version{Side: side, Tool: tool, Version: text}] = true
	}
}

func compareVersions(a, b Version) int {
	return cmp.Or(-cmp.Compare(a.Side, b.Side), cmp.Compare(a.Tool, b.Tool), cmp.Compare(a.Version, b.Version))
}
