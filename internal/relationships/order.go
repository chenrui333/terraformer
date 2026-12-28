// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"encoding/json/jsontext"
	"iter"
)

// Order lists the groups of a report, dependencies first. Almost every group
// has one member, so members are positions in the report's nodes and carry the
// group boundaries themselves.
type Order struct {
	nodes   Nodes
	members []uint32
}

const (
	flagLast    uint32 = 1 << iota // ends its group
	flagCycle                      // on the first member only
	memberShift = iota
)

func (o Order) Len() int {
	n := 0
	for _, m := range o.members {
		n += int(m & flagLast)
	}
	return n
}

func (o Order) All() iter.Seq[Group] {
	return func(yield func(Group) bool) {
		for members, cycle := range o.groups() {
			g := Group{Members: make([]string, len(members)), Cycle: cycle}
			for i, m := range members {
				g.Members[i] = o.nodes.Key(int(m >> memberShift))
			}
			if !yield(g) {
				return
			}
		}
	}
}

// Positions yields the members of each group by their position in the report's
// nodes. The slice is valid only until the next group.
func (o Order) Positions() iter.Seq2[[]int, bool] {
	return func(yield func([]int, bool) bool) {
		var positions []int
		for members, cycle := range o.groups() {
			positions = positions[:0]
			for _, m := range members {
				positions = append(positions, int(m>>memberShift))
			}
			if !yield(positions, cycle) {
				return
			}
		}
	}
}

func (o Order) groups() iter.Seq2[[]uint32, bool] {
	return func(yield func([]uint32, bool) bool) {
		start := 0
		for i, m := range o.members {
			if m&flagLast == 0 {
				continue
			}
			if !yield(o.members[start:i+1], o.members[start]&flagCycle != 0) {
				return
			}
			start = i + 1
		}
	}
}

// MarshalJSONTo writes an ordinary array of Group objects.
func (o Order) MarshalJSONTo(enc *jsontext.Encoder) error {
	if o.members == nil {
		return enc.WriteToken(jsontext.Null)
	}
	if err := enc.WriteToken(jsontext.BeginArray); err != nil {
		return err
	}
	// One group can have every node of a graph, so write its members one by one.
	var key []byte
	for members, cycle := range o.groups() {
		for _, token := range [...]jsontext.Token{jsontext.BeginObject, jsontext.String("members"), jsontext.BeginArray} {
			if err := enc.WriteToken(token); err != nil {
				return err
			}
		}
		for _, m := range members {
			key = o.nodes.appendQuoted(key[:0], m>>memberShift, quoteJSON)
			if err := enc.WriteValue(key); err != nil {
				return err
			}
		}
		for _, token := range [...]jsontext.Token{jsontext.EndArray, jsontext.String("cycle"), jsontext.Bool(cycle), jsontext.EndObject} {
			if err := enc.WriteToken(token); err != nil {
				return err
			}
		}
	}
	return enc.WriteToken(jsontext.EndArray)
}
