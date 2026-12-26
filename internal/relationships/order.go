// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"iter"
)

// Order lists the groups of a report, dependencies first. Almost every group
// has one member, so members are positions in the report's nodes and carry the
// group boundaries themselves.
type Order struct {
	nodes   []Node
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
				g.Members[i] = o.nodes[m>>memberShift].Key
			}
			if !yield(g) {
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
	var row Group
	for members, cycle := range o.groups() {
		row.Members, row.Cycle = row.Members[:0], cycle
		for _, m := range members {
			row.Members = append(row.Members, o.nodes[m>>memberShift].Key)
		}
		if err := jsonv2.MarshalEncode(enc, &row); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndArray)
}
