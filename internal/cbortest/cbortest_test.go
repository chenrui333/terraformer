// SPDX-License-Identifier: Apache-2.0

package cbortest

import (
	"encoding/hex"
	"strings"
	"testing"
)

// The first items are the examples of RFC 8949, appendix A.
func TestEncode(t *testing.T) {
	for want, v := range map[string]Value{
		"17":                 Uint(23),
		"6161":               String("a"),
		"64f0908591":         String("\U00010151"),
		"f5":                 Bool(true),
		"fbc010666666666666": Float64(-4.1),
		"80":                 List{},
		"a26161016162820203": Map{"b": List{Uint(2), Uint(3)}, "a": Uint(1)},
		"1b0000000000000018": Uint(24),
		"7b0000000000000018" + strings.Repeat("78", 24): String(strings.Repeat("x", 24)),
	} {
		if got := hex.EncodeToString(Encode(v)); got != want {
			t.Errorf("%#v: got %s, want %s", v, got, want)
		}
	}
}
