// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"cmp"
	"encoding/json"
	"encoding/json/jsontext"
	"iter"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/sorting"
)

// Nodes lists a report's nodes, sorted by key. All keys of one collection start
// with the same text, so each node holds the position of that text and its own
// ID, which is usually the same string as in the snapshot.
type Nodes struct {
	scopes     []string // Everything before the ID, sorted.
	ownerships []string
	rows       []node
}

type node struct {
	id         string // Escaped as in the key.
	scope      uint32
	status     uint32 // An ownership above flagUnresolved.
	dependents uint32
}

const (
	flagUnresolved uint32 = 1 << iota
	ownershipShift        = iota
)

func (n Nodes) Len() int { return len(n.rows) }

func (n Nodes) Key(i int) string {
	return n.scopes[n.rows[i].scope] + n.rows[i].id
}

func (n Nodes) Unresolved(i int) bool { return n.rows[i].status&flagUnresolved != 0 }

func (n Nodes) Ownership(i int) string { return n.ownerships[n.rows[i].status>>ownershipShift] }

func (n Nodes) Dependents(i int) int { return int(n.rows[i].dependents) }

func (n Nodes) At(i int) Node {
	return Node{Key: n.Key(i), Ownership: n.Ownership(i), Unresolved: n.Unresolved(i), Dependents: n.Dependents(i)}
}

func (n Nodes) All() iter.Seq2[int, Node] {
	return func(yield func(int, Node) bool) {
		for i := range n.rows {
			if !yield(i, n.At(i)) {
				return
			}
		}
	}
}

// Find returns the position of a full key.
func (n Nodes) Find(key string) (int, bool) {
	// A key has no other slashes than its separators.
	end := strings.LastIndexByte(key, '/') + 1
	scope, ok := slices.BinarySearch(n.scopes, key[:end])
	if !ok {
		return 0, false
	}
	return slices.BinarySearchFunc(n.rows, node{id: key[end:], scope: index32(scope)}, node.compare)
}

func (n node) compare(other node) int {
	return cmp.Or(cmp.Compare(n.scope, other.scope), cmp.Compare(n.id, other.id))
}

func (n Nodes) appendKey(b []byte, i uint32) []byte {
	return append(append(b, n.scopes[n.rows[i].scope]...), n.rows[i].id...)
}

// appendQuoted avoids a string for each key of each edge. Escaped keys are
// plain; quote handles any other text.
func (n Nodes) appendQuoted(b []byte, i uint32, quote func(string) string) []byte {
	start := len(b)
	b = n.appendKey(append(b, '"'), i)
	for _, c := range b[start+1:] {
		if c < ' ' || c > '~' || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return append(b[:start], quote(string(b[start+1:]))...)
		}
	}
	return append(b, '"')
}

// quoteJSON returns the original encoding/json format.
func quoteJSON(s string) string {
	text, _ := json.Marshal(s) // Strings always encode.
	return string(text)
}

// MarshalJSONTo writes an ordinary array of Node objects.
func (n Nodes) MarshalJSONTo(enc *jsontext.Encoder) error {
	if n.rows == nil {
		return enc.WriteToken(jsontext.Null)
	}
	if err := enc.WriteToken(jsontext.BeginArray); err != nil {
		return err
	}
	ownerships := make([]string, len(n.ownerships))
	for i, ownership := range n.ownerships {
		if ownership != "" {
			ownerships[i] = `,"ownership":` + quoteJSON(ownership)
		}
	}
	var row []byte
	for i, r := range n.rows {
		row = n.appendQuoted(append(row[:0], `{"key":`...), index32(i), quoteJSON)
		row = append(row, ownerships[r.status>>ownershipShift]...)
		row = append(row, `,"unresolved":`...)
		row = strconv.AppendBool(row, r.status&flagUnresolved != 0)
		row = append(row, `,"dependents":`...)
		row = strconv.AppendUint(row, uint64(r.dependents), 10)
		if err := enc.WriteValue(append(row, '}')); err != nil {
			return err
		}
	}
	return enc.WriteToken(jsontext.EndArray)
}

// A builder numbers nodes by first appearance until sort.
type builder struct {
	Nodes
	index  *keyIndex
	scoped map[Identity]uint32 // Without IDs.
	// Most targets are in the same collection as the one before.
	last      Identity
	lastScope uint32
}

func newBuilder(count int) *builder {
	return &builder{
		// Every normalized value, so that the order of inputs has no effect.
		Nodes:  Nodes{ownerships: []string{"", "account", "external", "unknown"}, rows: make([]node, 0, count)},
		index:  newKeyIndex(count),
		scoped: map[Identity]uint32{},
	}
}

func (b *builder) scope(id Identity) uint32 {
	id.ID = ""
	if id == b.last && len(b.scopes) != 0 {
		return b.lastScope
	}
	scope, ok := b.scoped[id]
	if !ok {
		scope = index32(len(b.scopes))
		b.scopes = append(b.scopes, id.Key())
		b.scoped[id] = scope
	}
	b.last, b.lastScope = id, scope
	return scope
}

func (b *builder) intern(id Identity) uint32 {
	n := node{id: url.QueryEscape(id.ID), scope: b.scope(id), status: flagUnresolved}
	i, ok := b.index.find(b.rows, n)
	if !ok {
		i = index32(len(b.rows))
		b.rows = append(b.rows, n)
		b.index.add(b.rows)
	}
	return i
}

func (b *builder) observe(i uint32, ownership string) {
	known := slices.Index(b.ownerships, ownership)
	if known < 0 {
		known = len(b.ownerships)
		b.ownerships = append(b.ownerships, ownership)
	}
	b.rows[i].status = index32(known) << ownershipShift
}

// sort orders nodes by key, and returns the new position of each number.
func (b *builder) sort() []uint32 {
	// No scope is a prefix of another: all end with their fourth slash. So
	// comparing scopes and then IDs is the same as comparing keys.
	sorted := slices.Sorted(slices.Values(b.scopes))
	ranks := make([]uint32, len(sorted))
	for i, scope := range b.scopes {
		rank, _ := slices.BinarySearch(sorted, scope)
		ranks[i] = index32(rank)
	}
	b.scopes, b.scoped, b.index = sorted, nil, nil
	// Until fan-in is counted, dependents carries the old number.
	for i := range b.rows {
		b.rows[i].scope, b.rows[i].dependents = ranks[b.rows[i].scope], index32(i)
	}
	sorting.Func(b.rows, node.compare)
	position := make([]uint32, len(b.rows))
	for i := range b.rows {
		position[b.rows[i].dependents] = index32(i)
		b.rows[i].dependents = 0
	}
	return position
}
