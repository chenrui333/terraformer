// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// A finished snapshot outlives its database. Counting the database as a
// prerequisite would ask for the backup to go first.
func TestFinishedSnapshotNeedsNoSource(t *testing.T) {
	for _, tc := range []struct {
		kind, status string
		edges        int
	}{
		{"aws_db_snapshot", "available", 1},
		{"aws_db_cluster_snapshot", "available", 1},
		{"aws_db_snapshot", "creating", 3},
		{"aws_db_snapshot", "", 3},
		{"aws_vpc", "available", 3}, // the relation alone means nothing
	} {
		s := inventory.Snapshot{Version: 1, Provider: "aws", Region: "us-east-1", Account: "111111111111", Collections: []inventory.Collection{
			{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: "copy", Ownership: "account",
				Config: map[string]string{"status": tc.status}, Links: []inventory.Link{
					{Relation: "copy-source", Type: tc.kind, ID: "original", Account: "222222222222"},
					{Relation: "encryption-key", Type: "aws_kms_key", ID: "key"},
					{Relation: "snapshot-of", Type: "aws_db_instance", ID: "database"},
				}}}},
		}}
		if err := s.Normalize(); err != nil {
			t.Fatal(err)
		}
		full, err := Build([]inventory.Snapshot{s}, nil, "", false)
		if err != nil || full.Edges.Len() != 3 {
			t.Fatalf("%+v: graph lost a relationship: %+v, %v", tc, full, err)
		}
		r, err := BuildMigration([]inventory.Snapshot{s})
		if err != nil || r.Edges.Len() != tc.edges {
			t.Errorf("%+v: %d prerequisites, %v", tc, r.Edges.Len(), err)
		}
	}
}
