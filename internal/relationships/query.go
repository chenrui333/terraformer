// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"errors"
	"iter"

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
func (q Query) traverse(nodes Nodes, root, target uint32, neighbors func(uint32) iter.Seq[uint32]) ([]bool, []string, error) {
	seen := make([]bool, nodes.Len())
	seen[root] = true
	var parent []uint32
	if q.To != "" {
		parent = make([]uint32, nodes.Len())
	}
	layer := []uint32{root}
	var next []uint32
	for depth := 0; len(layer) != 0; depth++ {
		if parent != nil && seen[target] {
			clear(seen)
			path := make([]string, depth+1)
			for i := depth; i >= 0; i-- {
				seen[target] = true
				path[i] = nodes.Key(int(target))
				target = parent[target]
			}
			return seen, path, nil
		}
		if q.Depth != nil && depth == *q.Depth {
			break
		}
		for _, v := range layer {
			for w := range neighbors(v) {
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
	if parent != nil {
		return nil, nil, errors.New("no path from --root to --to in the requested direction and depth")
	}
	return seen, nil, nil
}

// Keep the immediate evidence for each match, but never expand the scope.
func (q Query) filter(nodes []node, back incoming, scope []bool) []bool {
	keep := make([]bool, len(nodes))
	for i, node := range nodes {
		if scope != nil && !scope[i] || q.SharedOnly && node.dependents < 2 || q.UnresolvedOnly && node.status&flagUnresolved == 0 {
			continue
		}
		keep[i] = true
		for _, consumer := range back.at(index32(i)) {
			if scope == nil || scope[consumer] {
				keep[consumer] = true
			}
		}
	}
	return keep
}
