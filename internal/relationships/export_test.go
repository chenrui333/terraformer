// SPDX-License-Identifier: Apache-2.0

package relationships

import "slices"

// NodesOf keeps the order and the text of its arguments, valid keys or not.
func NodesOf(nodes ...Node) Nodes {
	n := Nodes{scopes: []string{""}, rows: []node{}}
	for _, row := range nodes {
		r := node{id: row.Key, status: index32(len(n.ownerships)) << ownershipShift, dependents: index32(row.Dependents)}
		if row.Unresolved {
			r.status |= flagUnresolved
		}
		n.ownerships = append(n.ownerships, row.Ownership)
		n.rows = append(n.rows, r)
	}
	return n
}

func (n Nodes) List() []Node {
	list := make([]Node, n.Len())
	for i, row := range n.All() {
		list[i] = row
	}
	return list
}

// position numbers keys by first appearance.
func position(nodes *Nodes, key string) uint32 {
	list := nodes.List()
	i := slices.IndexFunc(list, func(n Node) bool { return n.Key == key })
	if i < 0 {
		i = len(list)
		*nodes = NodesOf(append(list, Node{Key: key})...)
	}
	return index32(i)
}

func ReferencesOf(rows ...Reference) References {
	r := References{refs: []reference{}}
	for _, row := range rows {
		ref := reference{from: position(&r.nodes, row.From), to: position(&r.nodes, row.To), label: index32(len(r.relations)) << relationShift}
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

func OrderOf(groups ...Group) Order {
	o := Order{members: []uint32{}}
	for _, g := range groups {
		start := len(o.members)
		for _, key := range g.Members {
			o.members = append(o.members, position(&o.nodes, key)<<memberShift)
		}
		if g.Cycle {
			o.members[start] |= flagCycle
		}
		o.members[len(o.members)-1] |= flagLast
	}
	return o
}

func (o Order) Groups() []Group { return slices.Collect(o.All()) }
