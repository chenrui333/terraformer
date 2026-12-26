// SPDX-License-Identifier: Apache-2.0

package sorting

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"testing"
)

type row struct {
	key, position int
}

func compareRow(a, b row) int { return cmp.Compare(a.key, b.key) }

// Published files depend on the order that slices.SortFunc gave equal elements.
func TestFuncMatchesSlices(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible input.
	for size := range 300 {
		for _, keys := range []int{1, 3, 50, 1000} {
			rows := make([]row, size)
			for i := range rows {
				rows[i] = row{key: random.IntN(keys), position: i}
			}
			if size%3 == 0 { // Sorted input takes other paths.
				slices.SortStableFunc(rows, compareRow)
			}
			for name, sorts := range map[string][2]func([]row, func(a, b row) int){
				"Func":       {Func[[]row], slices.SortFunc[[]row]},
				"StableFunc": {StableFunc[[]row], slices.SortStableFunc[[]row]},
			} {
				got, want := slices.Clone(rows), slices.Clone(rows)
				sorts[0](got, compareRow)
				sorts[1](want, compareRow)
				if !slices.Equal(got, want) {
					t.Fatalf("%s ordered %d rows with %d keys differently", name, size, keys)
				}
			}
		}
	}
}
