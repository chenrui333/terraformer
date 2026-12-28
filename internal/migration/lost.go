// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Lost describes evidence that an earlier review had and the later one lacks,
// although what it described may still be there. Index 0 is the source. The
// tables under "Before and now" in docs/assurance.md are the rules, and the
// tests of the assess command read them from there.
type Lost struct {
	// Resources of the later review, by number, that a missing state owned.
	Owners [2]map[int]bool
	States [2]bool
	Scans  [2]int // types of one account and region
	// Nameless means that any review of the series lists a state without a lineage
	// on this side. Nothing can follow it, so nothing here settles who owns what.
	Nameless [2]bool
	// Added means that a context shows a type that the earlier one did not.
	Added bool
	// Unlisted means that a state is missing, even if it held nothing before. It
	// can own something by now.
	Unlisted bool
	// Open means that something is still missing, even if another gap hides it.
	Open bool
}

func (l *Lost) Any() bool {
	return l.States[0] || l.States[1] || l.Scans[0]+l.Scans[1] > 0
}

// Incomplete reports whether anything is missing at all. A state without a
// lineage does not concern what the scans themselves show, such as drift.
func (l *Lost) Incomplete() bool { return l.Any() || l.Nameless[0] || l.Nameless[1] }

// Memory keeps the evidence that the reviews of a series had and that no later
// one gave again or replaced. Its zero value is ready to use.
type Memory struct {
	scans  map[missing]bool
	states map[string]*missingState // by lineage
	// What listed states owned before a scan stopped showing it. They may still.
	hidden   map[string]*missingState
	nameless [2]bool        // see Lost
	first    map[string]int // the first review with each lineage
	review   int            // number of reviews before the next one
}

// missing names a scan by its type, its scope or the hash of its scope.
type missing struct {
	kind missingKind
	side int
	name string
}

type missingKind uint8

const (
	missingType missingKind = iota
	missingScope
	missingHash
)

// A missingState still holds what it held in the last review that listed it.
type missingState struct {
	side    int
	last    int               // number of that review
	objects map[string]string // types of resources under review, by object
	other   bool              // something that no review shows as a resource
}

// Next compares the next review with the one before it, and with all that is
// still missing from older ones. It was built from the supplied scopes, some of
// which can be empty. PrivateReview.Compare must accept both reviews.
func (m *Memory) Next(earlier, r *Report, supplied [2]map[string]bool) Lost {
	if m.scans == nil {
		m.scans, m.states, m.first = map[missing]bool{}, map[string]*missingState{}, map[string]int{}
		m.hidden = map[string]*missingState{}
	}
	l := Lost{Owners: [2]map[int]bool{{}, {}}}
	before, after := [2]*Report{earlier, earlier.Destination}, [2]*Report{r, r.Destination}
	m.restore(after, supplied)
	for i := range before {
		m.lostScans(&l, i, before[i], after[i], supplied[i])
	}
	for scan := range m.scans {
		l.Scans[scan.side]++
	}
	o := &succession{before, after, sameScope(earlier, earlier.Destination), r.Newer(earlier)}
	m.lostStates(&l, o)
	for _, sides := range [][2]*Report{before, after} {
		for i, side := range sides {
			m.nameless[i] = m.nameless[i] || side.Observation != nil && slices.Contains(side.Observation.Lineages, "")
		}
	}
	l.Nameless = m.nameless
	m.review++
	l.Open = len(m.scans)+len(m.states) > 0
	return l
}

// restore forgets every scan that a review shows or was built from.
func (m *Memory) restore(after [2]*Report, supplied [2]map[string]bool) {
	if len(m.scans) == 0 {
		return
	}
	var types, shown, hashes [2]map[string]bool
	for i, side := range after {
		types[i], shown[i], hashes[i] = side.scans(i), side.contexts(), make(map[string]bool)
		for scope := range supplied[i] {
			hashes[i][scopeHash(scope)] = true
		}
		for kind, ok := range types[i] {
			if o := side.Observation; ok && o != nil {
				hashes[i][scopeHash(Scope(o.Account, o.Region, kind))] = true
			}
		}
	}
	maps.DeleteFunc(m.scans, func(scan missing, _ bool) bool {
		switch scan.kind {
		case missingType:
			return types[scan.side][scan.name]
		case missingScope:
			return supplied[scan.side][scan.name] || shown[scan.side][scan.name]
		}
		return hashes[scan.side][scan.name]
	})
}

func scopeHash(scope string) string { return digest("coverage", strings.TrimSuffix(scope, "/")) }

// scans lists the types under review, and whether a scan covers them.
func (r *Report) scans(side int) map[string]bool {
	types := make(map[string]bool, len(r.Coverage))
	for _, c := range r.Coverage {
		types[c.Type] = scanned([2]string{c.Source, c.Destination}[side])
	}
	return types
}

// contexts lists the scopes that a side shows without having them under review.
func (r *Report) contexts() map[string]bool {
	set := make(map[string]bool)
	for i := range r.Nodes {
		if n := &r.Nodes[i]; n.Item == 0 && n.observed() {
			set[n.Key[:strings.LastIndexByte(n.Key, '/')+1]] = true
		}
	}
	return set
}

// Scope names the scan of one type like the start of a graph key.
func Scope(account, region, kind string) string {
	return relationships.Identity{Provider: "aws", Account: account, Region: region, Type: kind}.Key()
}

func scanned(status string) bool {
	switch status {
	case inventory.Complete, inventory.Incomplete, inventory.Denied, inventory.Unavailable:
		return true
	}
	return false
}

func (m *Memory) lostScans(l *Lost, side int, before, after *Report, supplied map[string]bool) {
	now := after.scans(side)
	for kind, ok := range before.scans(side) {
		// A type that only a context shows is no longer under review.
		if ok && !now[kind] {
			m.scans[missing{missingType, side, kind}] = true
		}
	}
	// A shared resource counts under its owner, not under the scanned account.
	earlier, shown := before.contexts(), after.contexts()
	for scope := range earlier {
		if !supplied[scope] && !shown[scope] {
			m.scans[missing{missingScope, side, scope}] = true
		}
	}
	// Without any resource, a gap leaves only the hash of its scope.
	hashes := make(map[string]string, len(supplied))
	for scope := range supplied {
		hashes[scopeHash(scope)] = scope
	}
	for kind, ok := range now {
		if o := after.Observation; ok && o != nil {
			scope := Scope(o.Account, o.Region, kind)
			hashes[scopeHash(scope)] = scope
		}
	}
	if before.Observation != nil {
		for _, c := range before.Observation.Claims {
			if c.Reason != "insufficient_discovery" || c.Node != 0 || !coverageGap(c) {
				continue
			}
			if scope := hashes[c.Subject]; scope == "" {
				m.scans[missing{missingHash, side, c.Subject}] = true
			} else {
				earlier[scope] = true
			}
		}
	}
	for scope := range shown {
		l.Added = l.Added || !earlier[scope]
	}
}

func coverageGap(c Claim) bool {
	return slices.ContainsFunc([]string{inventory.Incomplete, inventory.Denied, inventory.Unavailable}, func(status string) bool {
		return c.Detail == digest(status)
	})
}

// succession is two successive reviews whose resources can be compared by object.
type succession struct {
	before, after [2]*Report
	same          bool // both sides are one account and region, and can show the same resource
	newer         [2]bool
}

func (o *succession) key(side int, key string) string {
	if !o.same {
		key = [2]string{"source ", "destination "}[side] + key
	}
	return key
}

// scope splits an object. If both sides are the same, the given one counts.
func (o *succession) scope(side int, at string) (int, string) {
	if rest, ok := strings.CutPrefix(at, "source "); ok {
		return 0, rest
	}
	if rest, ok := strings.CutPrefix(at, "destination "); ok {
		return 1, rest
	}
	return side, at
}

// gone reports whether the later review proves that an object which it does not
// show is gone.
func (o *succession) gone(side int, at, kind string) bool {
	side, key := o.scope(side, at)
	return o.after[side].absent(side, key, kind, o.newer[side])
}

// lostStates accepts the absence of a state only if a new one, or a scan that
// no longer shows the resource, explains it. A state that the last review with
// the missing one knew can own a resource in addition to it, not instead of it.
// States without a lineage explain nothing.
func (m *Memory) lostStates(l *Lost, o *succession) {
	known, now := lineages(o.before), lineages(o.after)
	for lineage := range known {
		if _, ok := m.first[lineage]; !ok {
			m.first[lineage] = m.review
		}
	}
	for lineage := range now {
		if _, ok := m.first[lineage]; !ok {
			m.first[lineage] = m.review + 1
		}
		if s := m.states[lineage]; s != nil {
			m.hidden[lineage] = s
			delete(m.states, lineage)
		}
	}
	gone := make(map[string]bool)
	for lineage := range known {
		if now[lineage] == 0 {
			gone[lineage], l.Unlisted = true, true
		}
	}
	hold := func(set map[string]*missingState, side int, lineage string) *missingState {
		s := set[lineage]
		if s == nil {
			s = &missingState{side: side, objects: map[string]string{}}
			set[lineage] = s
		}
		s.last = m.review
		return s
	}
	for lineage := range gone {
		if s := m.hidden[lineage]; s != nil {
			s.last = m.review
			m.states[lineage] = s
			delete(m.hidden, lineage)
		}
	}
	if len(gone) > 0 {
		eachOwner(o.before, func(side int, n *Node, from int, lineage string) {
			if gone[lineage] {
				hold(m.states, from, lineage).objects[o.key(side, n.Key)] = n.Type
			}
		})
		for i := range o.before {
			if lostClaims(o.before[i], o.after[i], gone, func(lineage string) bool { return known[lineage] == 0 }) {
				// The claims are hashes, so any of the missing states may have held them.
				for _, lineage := range o.before[i].Observation.Lineages {
					if gone[lineage] {
						hold(m.states, i, lineage).other = true
					}
				}
			}
		}
	}
	// If a listed state goes missing after its scan, only this names its resources.
	if o.partial() || len(m.hidden) > 0 {
		shown := o.shown()
		eachOwner(o.before, func(side int, n *Node, from int, lineage string) {
			if at := o.key(side, n.Key); lineage != "" && !gone[lineage] && !shown[at] {
				hold(m.hidden, from, lineage).objects[at] = n.Type
			}
		})
		for lineage, s := range m.hidden {
			maps.DeleteFunc(s.objects, func(at, kind string) bool { return shown[at] || o.gone(s.side, at, kind) })
			if s.other = false; len(s.objects) == 0 {
				delete(m.hidden, lineage)
			}
		}
	}
	if len(m.states) == 0 {
		return
	}
	type claim struct{ owners, replaced, last int }
	claims := make(map[string]claim)
	for _, s := range m.states {
		for at := range s.objects {
			claims[at] = claim{owners: claims[at].owners + 1, last: max(claims[at].last, s.last)}
		}
	}
	eachOwner(o.after, func(side int, n *Node, _ int, lineage string) {
		at := o.key(side, n.Key)
		// A state without a lineage is never among the first.
		if c := claims[at]; c.owners > 0 && m.first[lineage] > c.last {
			c.replaced++
			claims[at] = c
		}
	})
	shown, exists := make(map[string]bool), make(map[string]bool)
	for i, side := range o.after {
		for j := range side.Nodes {
			n := &side.Nodes[j]
			at := o.key(i, n.Key)
			c := claims[at]
			switch {
			case c.owners == 0:
			case n.Item != 0:
				shown[at] = true
				if c.owners > c.replaced {
					l.Owners[i][n.Number] = true
				}
			case n.observed():
				exists[at] = true
			}
		}
	}
	for lineage, s := range m.states {
		hidden := s.other
		for at, kind := range s.objects {
			side, _ := o.scope(s.side, at)
			switch {
			case shown[at] && claims[at].owners <= claims[at].replaced:
				delete(s.objects, at)
			case shown[at], exists[at]:
				hidden = true
			case o.gone(s.side, at, kind):
				delete(s.objects, at)
			case o.after[side].complete(side, kind):
				hidden = true // the scan cannot show whether it still exists
			}
		}
		if !s.other && len(s.objects) == 0 {
			delete(m.states, lineage)
			continue
		}
		l.Unlisted = true
		// Without any state, the review already says that none was supplied.
		if hidden && !slices.Contains(o.after[s.side].Reasons, "state_not_supplied") {
			l.States[s.side] = true
		}
	}
}

// partial reports whether something can exist that the later review does not show.
func (o *succession) partial() bool {
	for i, side := range o.after {
		for _, c := range side.Coverage {
			if !side.complete(i, c.Type) || !adoption.ProvesAbsence(c.Type) {
				return true
			}
		}
	}
	return false
}

// shown lists the resources that the later review has under review.
func (o *succession) shown() map[string]bool {
	set := make(map[string]bool)
	for i, side := range o.after {
		for j := range side.Nodes {
			if n := &side.Nodes[j]; n.Item != 0 {
				set[o.key(i, n.Key)] = true
			}
		}
	}
	return set
}

// lostClaims covers what a missing state held without a resource under review.
func lostClaims(before, after *Report, gone map[string]bool, fresh func(string) bool) bool {
	x, y := before.Observation, after.Observation
	if x == nil || y == nil {
		return false
	}
	missing, replacing := 0, 0
	for _, lineage := range x.Lineages {
		if gone[lineage] {
			missing++
		}
	}
	for _, lineage := range y.Lineages {
		if fresh(lineage) {
			replacing++
		}
	}
	if missing == 0 {
		return false
	}
	reasons := []string{"state_only", "state_out_of_scope", "unsupported"}
	if x.Claims == nil || y.Claims == nil {
		// Older or very large reviews do not say what each state held.
		return replacing < missing && slices.ContainsFunc(reasons, func(reason string) bool { return slices.Contains(before.Reasons, reason) })
	}
	// Claims that only one review has, without those of states that both know.
	only := func(a, b *Observation, both func(string) bool) int {
		details := make(map[string]bool)
		for _, lineage := range a.Lineages {
			if lineage != "" && both(lineage) {
				details[digest(lineage)] = true
			}
		}
		other := make(map[string]bool, len(b.Claims))
		for _, c := range b.Claims {
			other[c.Subject] = true
		}
		count := 0
		for _, c := range a.Claims {
			if c.Node == 0 && slices.Contains(reasons, c.Reason) && !other[c.Subject] && !details[c.Detail] {
				count++
			}
		}
		return count
	}
	vanished := only(x, y, func(lineage string) bool { return !gone[lineage] })
	appeared := only(y, x, func(lineage string) bool { return !fresh(lineage) })
	return vanished > 0 && (vanished > appeared || replacing < missing)
}

// lineages counts the states of both sides that have one. The same one cannot be
// on both.
func lineages(sides [2]*Report) map[string]int {
	count := make(map[string]int)
	for _, side := range sides {
		if side.Observation != nil {
			for _, lineage := range side.Observation.Lineages {
				if lineage != "" {
					count[lineage]++
				}
			}
		}
	}
	return count
}

// eachOwner visits every claim on a resource under review, with the side whose
// state makes it.
func eachOwner(sides [2]*Report, visit func(side int, n *Node, from int, lineage string)) {
	for i, side := range sides {
		for j := range side.Nodes {
			n := &side.Nodes[j]
			if n.Item == 0 {
				continue
			}
			for k, states := range [2][]int{n.States, n.OtherStates} {
				from := (i + k) % 2
				if sides[from].Observation == nil {
					continue
				}
				for _, state := range states {
					visit(i, n, from, sides[from].Observation.Lineages[state-1])
				}
			}
		}
	}
}
