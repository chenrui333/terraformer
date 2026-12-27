// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"fmt"
	"io"
	"runtime"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// A large inventory leaves little room for its graph. Everything that is
// allocated counts, because nothing is collected before the graph is written.
func TestGraphMemory(t *testing.T) {
	const count, degree = 1 << 15, 4
	rows := make([]inventory.Resource, count)
	for i := range rows {
		rows[i] = inventory.Resource{ID: fmt.Sprintf("vpc-%017x", i), Ownership: "account"}
		for j := range min(i, degree) {
			rows[i].Links = append(rows[i].Links, inventory.Link{Type: "aws_vpc", ID: rows[((i-1)/2+j)%i].ID, Relation: "peer"})
		}
	}
	s := inventory.Snapshot{Version: 1, Provider: "aws", Account: "111111111111", Region: "us-east-1",
		Collections: []inventory.Collection{{Type: "aws_vpc", Status: inventory.Complete, Resources: rows}}}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r, err := BuildMigration([]inventory.Snapshot{s})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.JSON(io.Discard); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	// 32 for a node, 12 for each edge and the rest for indexes.
	if used := (after.TotalAlloc - before.TotalAlloc) / count; used > 145 {
		t.Errorf("a node with %d edges takes %d bytes", degree, used)
	} else {
		t.Logf("%d bytes for each node", used)
	}
}
