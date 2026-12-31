// SPDX-License-Identifier: Apache-2.0

// Package cbortest encodes the CBOR responses that tests serve to an AWS client.
package cbortest

import (
	"encoding/binary"
	"maps"
	"math"
	"slices"
)

// Value is an item that Encode accepts.
type Value interface{ append([]byte) []byte }

type (
	Map     map[string]Value
	List    []Value
	String  string
	Uint    uint64
	Float64 float64
	Bool    bool
)

// Encode returns the CBOR encoding of a value (RFC 8949).
func Encode(v Value) []byte { return v.append(nil) }

// head starts an item of a major type with its number or length, in the
// shortest form as services do.
func head(b []byte, major byte, n uint64) []byte {
	major <<= 5
	switch {
	case n < 24:
		return append(b, major|byte(n))
	case n <= math.MaxUint8:
		return append(b, major|24, byte(n))
	case n <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(b, major|25), uint16(n))
	case n <= math.MaxUint32:
		return binary.BigEndian.AppendUint32(append(b, major|26), uint32(n))
	}
	return binary.BigEndian.AppendUint64(append(b, major|27), n)
}

func (v Uint) append(b []byte) []byte   { return head(b, 0, uint64(v)) }
func (v String) append(b []byte) []byte { return append(head(b, 3, uint64(len(v))), v...) }

func (v List) append(b []byte) []byte {
	b = head(b, 4, uint64(len(v)))
	for _, item := range v {
		b = item.append(b)
	}
	return b
}

func (v Map) append(b []byte) []byte {
	b = head(b, 5, uint64(len(v)))
	for _, key := range slices.Sorted(maps.Keys(v)) {
		b = v[key].append(String(key).append(b))
	}
	return b
}

func (v Bool) append(b []byte) []byte {
	if v {
		return append(b, 0xf5)
	}
	return append(b, 0xf4)
}

func (v Float64) append(b []byte) []byte {
	return binary.BigEndian.AppendUint64(append(b, 0xfb), math.Float64bits(float64(v)))
}
