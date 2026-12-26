// SPDX-License-Identifier: Apache-2.0

package relationships_test

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Exhaust the directed graphs on three nodes, including isolated vertices,
// self edges and cycles. Use transitive closure as an independent oracle.
func TestScopedTraversal(t *testing.T) {
	const prefix = "p/a/r/t/"
	ids := [...]string{"a", "b", "c"}
	const n = len(ids)
	for mask := range 1 << (n * n) {
		var paths [n][n]bool
		rows := make([]inventory.Resource, n)
		for i, from := range ids {
			rows[i] = inventory.Resource{ID: from, Ownership: "unknown"}
			for j, to := range ids {
				if mask&(1<<(i*n+j)) != 0 {
					paths[i][j] = true
					rows[i].Links = append(rows[i].Links, inventory.Link{Type: "t", Relation: "uses", ID: to})
				}
			}
		}
		for k := range n {
			for i := range n {
				for j := range n {
					paths[i][j] = paths[i][j] || paths[i][k] && paths[k][j]
				}
			}
		}
		s := inventory.Snapshot{Version: 1, Provider: "p", Account: "a", Region: "r", Collections: []inventory.Collection{{Type: "t", Status: inventory.Complete, Resources: rows}}}
		if err := s.Normalize(); err != nil {
			t.Fatal(err)
		}
		for root, id := range ids {
			for _, reverse := range []bool{false, true} {
				r, err := relationships.Build([]inventory.Snapshot{s}, nil, prefix+id, reverse)
				if err != nil {
					t.Fatal(err)
				}
				group := map[string]int{}
				for g, component := range r.MigrationOrder.Groups() {
					for _, key := range component.Members {
						group[key] = g
					}
				}
				for i, from := range ids {
					g, ok := group[prefix+from]
					want := i == root || reverse && paths[i][root] || !reverse && paths[root][i]
					if ok != want || ok && r.MigrationOrder.Groups()[g].Cycle != paths[i][i] {
						t.Fatalf("graph=%09b root=%s reverse=%t node=%s groups=%v", mask, id, reverse, from, r.MigrationOrder.Groups())
					}
					for j, to := range ids {
						h, included := group[prefix+to]
						if ok && included && paths[i][j] && (g < h || (g == h) != paths[j][i]) {
							t.Fatalf("graph=%09b: dependency %s -> %s ordered incorrectly: %v", mask, from, to, r.MigrationOrder.Groups())
						}
					}
				}
			}
		}
	}
}
