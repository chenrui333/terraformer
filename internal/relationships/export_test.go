// SPDX-License-Identifier: Apache-2.0

package relationships

import "slices"

// ReferencesOf numbers endpoints by first appearance.
func ReferencesOf(rows ...Reference) References {
	r := References{refs: []reference{}}
	intern := func(key string) uint32 {
		i := slices.IndexFunc(r.nodes, func(n Node) bool { return n.Key == key })
		if i < 0 {
			i = len(r.nodes)
			r.nodes = append(r.nodes, Node{Key: key})
		}
		return index32(i)
	}
	for _, row := range rows {
		ref := reference{from: intern(row.From), to: intern(row.To), label: index32(len(r.relations)) << relationShift}
		if row.Inferred {
			ref.label |= flagInferred
		}
		if row.CrossAccount {
			ref.label |= flagCross
		}
		r.relations = append(r.relations, row.Relation)
		r.refs = append(r.refs, ref)
	}
	return r
}
