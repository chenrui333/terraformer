// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"maps"
	"slices"
	"strings"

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
	// Added means that a context shows a type that the earlier one did not.
	Added bool
	// Unlisted means that a state is missing, even if it held nothing before. It
	// can own something by now.
	Unlisted bool
	// Names of the missing scans and states, which identify them. A later review
	// can list them again.
	Names map[Missing]bool
}

// Missing names a state by its lineage, or a scan by its type, its scope or the
// hash of its scope.
type Missing struct {
	kind missingKind
	side int
	name string
}

type missingKind uint8

const (
	missingState missingKind = iota
	missingType
	missingScope
	missingHash
)

// State reports whether a state is missing, not a scan.
func (m Missing) State() bool { return m.kind == missingState }

// Restored removes everything that a review shows or was built from.
func (r *Report) Restored(names map[Missing]bool, supplied [2]map[string]bool) {
	if len(names) == 0 {
		return
	}
	states := lineages([2]*Report{r, r.Destination})
	var types, shown, hashes [2]map[string]bool
	for i, side := range []*Report{r, r.Destination} {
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
	for m := range names {
		var back bool
		switch m.kind {
		case missingState:
			back = states[m.name] > 0
		case missingType:
			back = types[m.side][m.name]
		case missingScope:
			back = supplied[m.side][m.name] || shown[m.side][m.name]
		case missingHash:
			back = hashes[m.side][m.name]
		}
		if back {
			delete(names, m)
		}
	}
}

// Recall adds what a review still lacks from reviews before the last one. That
// neither of the last two has it does not make it irrelevant.
func (l *Lost) Recall(r *Report, earlier map[Missing]bool, supplied [2]map[string]bool) {
	names := maps.Clone(earlier)
	r.Restored(names, supplied)
	for m := range names {
		if l.Names[m] {
			continue
		}
		if l.Names == nil {
			l.Names = map[Missing]bool{}
		}
		l.Names[m] = true
		if m.State() {
			l.States[m.side] = true
		} else {
			l.Scans[m.side]++
		}
	}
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
		if n := &r.Nodes[i]; n.Item == 0 && n.Stage > 0 {
			set[n.Key[:strings.LastIndexByte(n.Key, '/')+1]] = true
		}
	}
	return set
}

func (l *Lost) Any() bool {
	return l.States[0] || l.States[1] || l.Scans[0]+l.Scans[1] > 0
}

// Scope names the scan of one type like the start of a graph key.
func Scope(account, region, kind string) string {
	return relationships.Identity{Provider: "aws", Account: account, Region: region, Type: kind}.Key()
}

// LostSince compares two reviews that PrivateReview.Compare accepts. The later
// one was built from the supplied scopes, some of which can be empty.
func (r *Report) LostSince(earlier *Report, supplied [2]map[string]bool) Lost {
	l := Lost{Owners: [2]map[int]bool{{}, {}}, Names: map[Missing]bool{}}
	before, after := [2]*Report{earlier, earlier.Destination}, [2]*Report{r, r.Destination}
	for i := range before {
		l.lostScans(i, before[i], after[i], supplied[i])
	}
	l.lostStates(before, after)
	return l
}

func scanned(status string) bool {
	switch status {
	case inventory.Complete, inventory.Incomplete, inventory.Denied, inventory.Unavailable:
		return true
	}
	return false
}

func (l *Lost) lostScans(side int, before, after *Report, supplied map[string]bool) {
	now := after.scans(side)
	for kind, ok := range before.scans(side) {
		// A type that only a context shows is no longer under review.
		if ok && !now[kind] {
			l.lose(side, missingType, kind)
		}
	}
	// A shared resource counts under its owner, not under the scanned account.
	earlier, shown := before.contexts(), after.contexts()
	for scope := range earlier {
		if !supplied[scope] && !shown[scope] {
			l.lose(side, missingScope, scope)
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
				l.lose(side, missingHash, c.Subject)
			} else {
				earlier[scope] = true
			}
		}
	}
	for scope := range shown {
		l.Added = l.Added || !earlier[scope]
	}
}

func (l *Lost) lose(side int, kind missingKind, name string) {
	l.Scans[side]++
	l.Names[Missing{kind, side, name}] = true
}

func coverageGap(c Claim) bool {
	return slices.ContainsFunc([]string{inventory.Incomplete, inventory.Denied, inventory.Unavailable}, func(status string) bool {
		return c.Detail == digest(status)
	})
}

// lostStates accepts the absence of a state only if a new one, or a scan that
// no longer shows the resource, explains it. A state that both reviews know
// can own a resource in addition to the missing one, not instead of it.
func (l *Lost) lostStates(before, after [2]*Report) {
	known, now := lineages(before), lineages(after)
	gone := make(map[string]bool)
	for lineage, n := range known {
		if n > now[lineage] {
			gone[lineage] = true
		}
	}
	if len(gone) == 0 {
		return
	}
	l.Unlisted = true
	// A new state without a lineage counts, but Compare reports it as unverified.
	fresh := func(lineage string) bool { return known[lineage] == 0 }
	supplied := func(side int) bool { return !slices.Contains(after[side].Reasons, "state_not_supplied") }
	// Within one account, both sides can show the same resource.
	object := func(side int, key string) string {
		if !sameScope(before[0], before[1]) {
			key = [2]string{"source ", "destination "}[side] + key
		}
		return key
	}
	type missing struct {
		owners   int
		side     int
		lineages []string
	}
	held := make(map[string]missing)
	eachOwner(before, func(side int, n *Node, from int, lineage string) {
		if gone[lineage] {
			at := object(side, n.Key)
			held[at] = missing{held[at].owners + 1, from, append(held[at].lineages, lineage)}
		}
	})
	replaced := make(map[string]int)
	eachOwner(after, func(side int, n *Node, _ int, lineage string) {
		if at := object(side, n.Key); held[at].owners > 0 && fresh(lineage) {
			replaced[at]++
		}
	})
	for i, side := range after {
		for j := range side.Nodes {
			n := &side.Nodes[j]
			if n.Item == 0 {
				continue
			}
			if at := object(i, n.Key); held[at].owners > replaced[at] {
				l.Owners[i][n.Number] = true
				if supplied(held[at].side) {
					l.States[held[at].side] = true
					for _, lineage := range held[at].lineages {
						l.Names[Missing{side: held[at].side, name: lineage}] = true
					}
				}
			}
		}
	}
	for i := range before {
		if supplied(i) && lostClaims(before[i], after[i], gone, fresh) {
			l.States[i] = true
			// The claims are hashes, so any of the missing states may have held them.
			for _, lineage := range before[i].Observation.Lineages {
				if gone[lineage] {
					l.Names[Missing{side: i, name: lineage}] = true
				}
			}
		}
	}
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

// lineages counts the states of both sides. The same one cannot be on both.
func lineages(sides [2]*Report) map[string]int {
	count := make(map[string]int)
	for _, side := range sides {
		if side.Observation != nil {
			for _, lineage := range side.Observation.Lineages {
				count[lineage]++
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
