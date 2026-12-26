// SPDX-License-Identifier: Apache-2.0

// Package sorting orders slices without compiling a sort for each element type.
// slices.SortFunc adds some 20 KiB per struct type to every released binary.
package sorting

import "sort"

// Func sorts like slices.SortFunc. Both use the same algorithm, so even equal
// elements end up in the same order.
func Func[S ~[]E, E any](s S, compare func(a, b E) int) {
	sort.Slice(s, func(i, j int) bool { return compare(s[i], s[j]) < 0 })
}

// StableFunc sorts like slices.SortStableFunc.
func StableFunc[S ~[]E, E any](s S, compare func(a, b E) int) {
	sort.SliceStable(s, func(i, j int) bool { return compare(s[i], s[j]) < 0 })
}
