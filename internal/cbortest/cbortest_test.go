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
		"17":                                 Uint(23),
		"6161":                               String("a"),
		"64f0908591":                         String("\U00010151"),
		"f5":                                 Bool(true),
		"fbc010666666666666":                 Float64(-4.1),
		"80":                                 List{},
		"a26161016162820203":                 Map{"b": List{Uint(2), Uint(3)}, "a": Uint(1)},
		"1818":                               Uint(24),
		"18ff":                               Uint(255),
		"190100":                             Uint(256),
		"19ffff":                             Uint(65535),
		"1a00010000":                         Uint(65536),
		"1affffffff":                         Uint(4294967295),
		"1b0000000100000000":                 Uint(4294967296),
		"1bffffffffffffffff":                 Uint(18446744073709551615),
		"7818" + strings.Repeat("78", 24):    String(strings.Repeat("x", 24)),
		"790100" + strings.Repeat("78", 256): String(strings.Repeat("x", 256)),
	} {
		if got := hex.EncodeToString(Encode(v)); got != want {
			t.Errorf("%#v: got %s, want %s", v, got, want)
		}
	}
}
