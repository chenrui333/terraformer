// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"errors"
	"slices"

	"github.com/chenrui333/terraformer/internal/relationships"
)

// The existing SCC order is dependency-first. Number parallel review batches
// by depth. Inferred edges defer review and block decisions, but never
// establish execution order or prove an impact.
func (r *Report) dependencies(graph relationships.Report, index map[string]int, impact string) error {
	outgoing := make([][]int, len(r.Nodes)+1)
	var reverse [][]int
	if impact != "" {
		if index[impact] == 0 {
			return errors.New("unknown impact root; supply a full graph key")
		}
		reverse = make([][]int, len(outgoing))
	}
	for ref := range graph.Edges.All() {
		from, to := index[ref.From], index[ref.To]
		e := Edge{From: from, To: to, Inferred: ref.Inferred, CrossAccount: ref.CrossAccount}
		r.Edges = append(r.Edges, e)
		if reverse != nil {
			reverse[to] = append(reverse[to], from)
		}
		n := &r.Nodes[from-1]
		if graph.Nodes[to-1].Unresolved {
			n.mark("missing_dependency")
			r.flag("missing_dependency", 3)
		}
		if e.Inferred {
			n.mark("inferred_dependency")
			r.flag("inferred_dependency", 3)
		}
		outgoing[from] = append(outgoing[from], to)
	}
	cycle := 0
	for g := range graph.MigrationOrder.All() {
		stage := 1
		if g.Cycle {
			cycle++
			r.flag("cycle", 6)
		}
		for _, key := range g.Members {
			n := &r.Nodes[index[key]-1]
			if g.Cycle {
				n.Cycle = cycle
				n.mark("cycle")
			}
			for _, dep := range outgoing[n.Number] {
				other := &r.Nodes[dep-1]
				if graph.Nodes[dep-1].Unresolved {
					// Only omitted generated Secrets have outgoing edges
					// without an observation. Their generators are observed
					// nodes in this or an earlier SCC. Count their depth,
					// keeping the missing Secret itself at stage zero.
					for _, producer := range outgoing[dep] {
						stage = max(stage, r.Nodes[producer-1].Stage+1)
					}
					continue
				}
				if other.Stage == 0 {
					continue
				}
				stage = max(stage, other.Stage+1)
				if other.Blocked {
					n.mark("blocked_dependency")
					r.flag("blocked_dependency", 6)
				}
			}
		}
		for _, key := range g.Members {
			r.Nodes[index[key]-1].Stage = stage
		}
	}
	if reverse != nil {
		seen := make([]bool, len(reverse))
		root := index[impact]
		seen[root] = true
		queue := []int{root}
		for i := 0; i < len(queue); i++ {
			for _, next := range reverse[queue[i]] {
				if !seen[next] {
					seen[next] = true
					queue = append(queue, next)
				}
			}
		}
		r.Impact = queue[1:]
		slices.Sort(r.Impact)
		r.ImpactRoot = root
	}
	return nil
}
