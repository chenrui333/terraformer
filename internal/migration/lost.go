// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"slices"
	"strings"
)

// Lost describes evidence that an earlier review had and the later one lacks,
// although what it described may still be there. Index 0 is the source.
type Lost struct {
	// Resources of the later review, by number, whose owner went missing
	// together with the state that named it.
	Owners [2]map[int]bool
	States [2]bool
	// Collections of context inventories.
	Contexts [2]int
}

func (l *Lost) Any() bool {
	return l.States[0] || l.States[1] || l.Contexts[0]+l.Contexts[1] > 0
}

// LostSince compares two reviews that PrivateReview.Compare accepts. A state
// that owned nothing, or whose resources have another owner now, is not lost.
func (r *Report) LostSince(earlier *Report) Lost {
	var l Lost
	before, after := [2]*Report{earlier, earlier.Destination}, [2]*Report{r, r.Destination}
	var gone [2]map[string]bool
	for i := range before {
		gone[i] = goneStates(before[i], after[i])
		l.Owners[i] = make(map[int]bool)
		l.Contexts[i] = goneContexts(before[i], after[i])
		if len(gone[i]) > 0 && !slices.Contains(after[i].Reasons, "state_not_supplied") {
			// Claims without a resource vanish with their state.
			for _, reason := range []string{"state_only", "state_out_of_scope", "unsupported"} {
				l.States[i] = l.States[i] || slices.Contains(before[i].Reasons, reason) && !slices.Contains(after[i].Reasons, reason)
			}
		}
	}
	if len(gone[0])+len(gone[1]) == 0 {
		return l
	}
	for i := range before {
		owners := make(map[string]int)
		from := make(map[string]int) // side of the missing state
		for j := range before[i].Nodes {
			n := &before[i].Nodes[j]
			for k, states := range [2][]int{n.States, n.OtherStates} {
				side := (i + k) % 2
				for _, state := range states {
					if n.Item != 0 && gone[side][before[side].Observation.Lineages[state-1]] {
						owners[n.Key], from[n.Key] = len(n.States)+len(n.OtherStates), side
					}
				}
			}
		}
		for j := range after[i].Nodes {
			n := &after[i].Nodes[j]
			if n.Item != 0 && len(n.States)+len(n.OtherStates) < owners[n.Key] {
				l.Owners[i][n.Number] = true
				if side := from[n.Key]; !slices.Contains(after[side].Reasons, "state_not_supplied") {
					l.States[side] = true
				}
			}
		}
	}
	return l
}

// goneStates lists the lineages that only the earlier review has. An empty
// one stands for all states without a lineage.
func goneStates(before, after *Report) map[string]bool {
	if before.Observation == nil || after.Observation == nil {
		return nil
	}
	count := make(map[string]int)
	for _, lineage := range before.Observation.Lineages {
		count[lineage]++
	}
	for _, lineage := range after.Observation.Lineages {
		count[lineage]--
	}
	gone := make(map[string]bool)
	for lineage, n := range count {
		if n > 0 {
			gone[lineage] = true
		}
	}
	return gone
}

// goneContexts counts account, region and type combinations that only the
// earlier context shows. A review does not record empty collections, so the
// last resource of one can also have been deleted.
func goneContexts(before, after *Report) int {
	scopes := func(r *Report) map[string]bool {
		set := make(map[string]bool)
		for i := range r.Nodes {
			if n := &r.Nodes[i]; n.Item == 0 && n.Stage > 0 {
				set[n.Key[:strings.LastIndexByte(n.Key, '/')+1]] = true
			}
		}
		return set
	}
	now, count := scopes(after), 0
	for scope := range scopes(before) {
		if !now[scope] {
			count++
		}
	}
	return count
}
