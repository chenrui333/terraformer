// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"cmp"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"iter"
)

// References lists a report's edges, sorted by source, target and relation.
// Dense graphs have far more edges than nodes, so each edge holds positions in
// the report's nodes and relation names instead of repeating their strings.
type References struct {
	nodes     []Node
	relations []string
	refs      []reference
}

// The label keeps the relation above the flags. Comparing positions and
// labels then matches comparing the strings that they stand for.
type reference struct{ from, to, label uint32 }

const (
	flagCross    uint32 = 1 << iota
	flagRelative        // The target is not a node; see build.
	flagInferred
	relationShift = iota
	maxPositions  = 1 << (32 - relationShift)
)

// index32 needs no check of its own: build bounds nodes and references together.
func index32(i int) uint32 {
	return uint32(i) //nolint:gosec // at most maxPositions
}

func (r reference) compare(other reference) int {
	return cmp.Or(cmp.Compare(r.from, other.from), cmp.Compare(r.to, other.to), cmp.Compare(r.label, other.label))
}

func (r References) Len() int { return len(r.refs) }

func (r References) All() iter.Seq[Reference] {
	return func(yield func(Reference) bool) {
		for _, ref := range r.refs {
			if !yield(r.expand(ref)) {
				return
			}
		}
	}
}

func (r References) expand(ref reference) Reference {
	return Reference{
		From: r.nodes[ref.from].Key, To: r.nodes[ref.to].Key, Relation: r.relations[ref.label>>relationShift],
		Inferred: ref.label&flagInferred != 0, CrossAccount: ref.label&flagCross != 0,
	}
}

// labels renders each distinct edge label once, not once per edge.
func (r References) labels(render func(string) string) func(reference) string {
	cache := map[uint32]string{}
	return func(ref reference) string {
		text, ok := cache[ref.label]
		if !ok {
			text = render(r.expand(ref).label())
			cache[ref.label] = text
		}
		return text
	}
}

// MarshalJSONTo writes an ordinary array of Reference objects.
func (r References) MarshalJSONTo(enc *jsontext.Encoder) error {
	if r.refs == nil {
		return enc.WriteToken(jsontext.Null)
	}
	if err := enc.WriteToken(jsontext.BeginArray); err != nil {
		return err
	}
	var row Reference
	for _, ref := range r.refs {
		row = r.expand(ref)
		if err := jsonv2.MarshalEncode(enc, &row); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndArray)
}
