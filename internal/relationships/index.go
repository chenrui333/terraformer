// SPDX-License-Identifier: Apache-2.0

package relationships

import "hash/maphash"

// keyIndex finds nodes by scope and ID while a graph is built. A map would keep
// another copy of both, in tables that are half empty; the nodes already have
// them, so only their positions are stored.
type keyIndex struct {
	seed maphash.Seed
	// One more than a position, or zero. The length is a power of two, and a
	// key is in the first slot from its hash that is not taken by another.
	slots []uint32
}

func newKeyIndex(count int) *keyIndex {
	size := 16
	for size < 2*count {
		size *= 2
	}
	return &keyIndex{maphash.MakeSeed(), make([]uint32, size)}
}

func (x *keyIndex) mask() uint64 {
	return uint64(len(x.slots) - 1) //nolint:gosec // never empty
}

// The same ID can be in many scopes.
func (x *keyIndex) hash(n node) uint64 {
	return maphash.String(x.seed, n.id) + uint64(n.scope)*0x9E3779B97F4A7C15
}

func (x *keyIndex) find(nodes []node, key node) (uint32, bool) {
	mask := x.mask()
	for i := x.hash(key) & mask; x.slots[i] != 0; i = (i + 1) & mask {
		if n := x.slots[i] - 1; nodes[n].scope == key.scope && nodes[n].id == key.id {
			return n, true
		}
	}
	return 0, false
}

// add indexes the last node, whose key must be new.
func (x *keyIndex) add(nodes []node) {
	first := len(nodes) - 1
	if 4*len(nodes) > 3*len(x.slots) {
		x.slots, first = make([]uint32, 2*len(x.slots)), 0
	}
	mask := x.mask()
	for n := first; n < len(nodes); n++ {
		i := x.hash(nodes[n]) & mask
		for x.slots[i] != 0 {
			i = (i + 1) & mask
		}
		x.slots[i] = index32(n) + 1
	}
}
