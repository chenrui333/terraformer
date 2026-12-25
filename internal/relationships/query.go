// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"errors"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// Query selects an induced subgraph. A nil Depth leaves traversal unlimited.
type Query struct {
	Root, To                   string
	Reverse                    bool
	Depth                      *int
	SharedOnly, UnresolvedOnly bool
}

// Explore selects observations without changing global coverage or fan-in counts.
func Explore(snapshots []inventory.Snapshot, extra []Edge, q Query) (Report, error) {
	if q.Root == "" && (q.To != "" || q.Depth != nil) {
		return Report{}, errors.New("--to and --depth require --root")
	}
	if q.Depth != nil && *q.Depth < 0 {
		return Report{}, errors.New("--depth must be non-negative")
	}
	if q.To != "" && (q.SharedOnly || q.UnresolvedOnly) {
		return Report{}, errors.New("--to cannot be combined with --shared-only or --unresolved-only")
	}
	return build(snapshots, extra, q, false)
}

// Breadth-first layers and key-sorted neighbors break shortest-path ties
// by the first differing key, independent of input order in either direction.
func (q Query) traverse(nodes []Node, index map[string]int, adj neighbors) ([]bool, []string, error) {
	root := index[q.Root]
	seen := make([]bool, len(nodes))
	seen[root] = true
	var parent []int
	target := -1
	if q.To != "" {
		target = index[q.To]
		parent = make([]int, len(nodes))
	}
	layer := []int{root}
	var next []int
	for depth := 0; len(layer) != 0; depth++ {
		if target >= 0 && seen[target] {
			clear(seen)
			path := make([]string, depth+1)
			for i := depth; i >= 0; i-- {
				seen[target] = true
				path[i] = nodes[target].Key
				target = parent[target]
			}
			return seen, path, nil
		}
		if q.Depth != nil && depth == *q.Depth {
			break
		}
		for _, v := range layer {
			for _, w := range adj.at(v) {
				if seen[w] {
					continue
				}
				seen[w] = true
				if parent != nil {
					parent[w] = v
				}
				next = append(next, w)
			}
		}
		layer, next = next, layer[:0]
	}
	if target >= 0 {
		return nil, nil, errors.New("no path from --root to --to in the requested direction and depth")
	}
	return seen, nil, nil
}

// Keep the immediate evidence for each match, but never expand the scope.
func (q Query) filter(nodes []Node, back neighbors, scope []bool) []bool {
	keep := make([]bool, len(nodes))
	for i, node := range nodes {
		if scope != nil && !scope[i] || q.SharedOnly && node.Dependents < 2 || q.UnresolvedOnly && !node.Unresolved {
			continue
		}
		keep[i] = true
		for _, consumer := range back.at(i) {
			if scope == nil || scope[consumer] {
				keep[consumer] = true
			}
		}
	}
	return keep
}
