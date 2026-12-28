// SPDX-License-Identifier: Apache-2.0

package migration

import "slices"

// nameless remembers what states without a lineage claimed. No review can show
// that such a state is, or is not, one of an earlier review. So whatever one
// owned together with, before or after another state stays in doubt. That ends
// when two successive complete reviews show exactly one owner, which has a
// lineage, and no state without one is left on the side that made the claim.
type nameless struct {
	hidden map[string]owners // as last shown, while no scan shows the resource
	doubts map[string]owners
	unseen [2]bool // a claim on something that no scan ever showed is gone
}

// owners counts the states that claim one resource.
type owners struct {
	side            int // of the resource
	kind            string
	named, nameless int
	from            [2]bool // sides of the states without a lineage
}

func (o owners) settled() bool { return o.named == 1 && o.nameless == 0 }

func (n *nameless) next(l *Lost, o *succession) {
	present := [2][2]bool{}
	for t, sides := range [2][2]*Report{o.before, o.after} {
		for i, side := range sides {
			present[t][i] = side.Observation != nil && slices.Contains(side.Observation.Lineages, "")
		}
	}
	if present == [2][2]bool{} && len(n.hidden)+len(n.doubts) == 0 && n.unseen == [2]bool{} {
		return
	}
	if n.doubts == nil {
		n.hidden, n.doubts = map[string]owners{}, map[string]owners{}
	}
	before, after, shown := o.claims(o.before), o.claims(o.after), o.shown()
	for at, old := range before {
		n.hidden[at] = old
	}
	for at, now := range after {
		if now.nameless > 0 && now.named+now.nameless > 1 {
			n.doubts[at] = now
		}
	}
	appeared := [2]int{}
	for at, now := range after {
		if _, known := n.hidden[at]; !known && now.nameless > 0 {
			appeared[now.side] += now.nameless
		}
	}
	for at, old := range n.hidden {
		now := after[at]
		switch {
		case !shown[at]:
			if !o.gone(old.side, at, old.kind) {
				continue
			}
		// One such state that owns it alone in both reviews is no conflict.
		case old.nameless > 0 && (old.named+old.nameless > 1 || now.named != 0 || now.nameless != 1), now.nameless > 0 && old.named > 0:
			for i := range old.from {
				old.from[i] = old.from[i] || now.from[i]
			}
			n.doubts[at] = old
		}
		delete(n.hidden, at)
	}
	for at, doubt := range n.doubts {
		side, _ := o.scope(doubt.side, at)
		quiet := !slices.ContainsFunc([]int{0, 1}, func(from int) bool { return doubt.from[from] && (present[0][from] || present[1][from]) })
		switch {
		case !shown[at] && o.gone(doubt.side, at, doubt.kind),
			quiet && before[at].settled() && after[at].settled() && o.newer[side] && o.before[side].complete(side, doubt.kind) && o.after[side].complete(side, doubt.kind):
			delete(n.doubts, at)
		default:
			l.Doubts[side]++
		}
	}
	for i, side := range o.after {
		for j := range side.Nodes {
			if node := &side.Nodes[j]; node.Item != 0 && len(n.doubts) > 0 {
				if _, open := n.doubts[o.key(i, node.Key)]; open {
					l.Owners[i][node.Number] = true
				}
			}
		}
		if n.unseen[i] = n.unseen[i] || unseenClaims(o.before[i], side) > appeared[i]; n.unseen[i] {
			l.Doubts[i]++
		}
	}
}

// claims sums up the owners of each resource under review that has one.
func (o *succession) claims(sides [2]*Report) map[string]owners {
	set := make(map[string]owners)
	eachOwner(sides, func(side int, n *Node, from int, lineage string) {
		at := o.key(side, n.Key)
		sum := set[at]
		sum.side, sum.kind = side, n.Type
		if lineage == "" {
			sum.nameless++
			sum.from[from] = true
		} else {
			sum.named++
		}
		set[at] = sum
	})
	return set
}

// unseenClaims counts the claims without a resource that states without a
// lineage made, and that the later review does not have.
func unseenClaims(before, after *Report) int {
	x, y := before.Observation, after.Observation
	if x == nil || y == nil || !slices.Contains(x.Lineages, "") {
		return 0
	}
	unseen := func(c Claim) bool {
		return c.Node == 0 && c.Detail == "" && slices.Contains([]string{"state_only", "state_out_of_scope", "unsupported"}, c.Reason)
	}
	count := 0
	kept := make(map[string]bool, len(y.Claims))
	for _, c := range y.Claims {
		if unseen(c) {
			kept[c.Subject] = true
		}
	}
	for _, c := range x.Claims {
		if unseen(c) && !kept[c.Subject] {
			count++
		}
	}
	return count
}
