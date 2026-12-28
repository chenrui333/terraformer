// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// A finished snapshot outlives its database. Counting the database as a
// prerequisite would ask for the backup to go first.
func TestFinishedCopyNeedsNoSource(t *testing.T) {
	for _, source := range []string{"original", "arn:aws:rds:us-east-1:111111111111:snapshot:rds:db-2027-01-01", "arn:aws:rds:us-east-1:111111111111:snapshot:awsbackup:job-1"} {
		for status, edges := range map[string]int{"available": 1, "creating": 2} {
			s := inventory.Snapshot{Version: 1, Provider: "aws", Region: "us-east-1", Account: "111111111111", Collections: []inventory.Collection{
				{Type: "aws_db_snapshot", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "copy", Ownership: "account",
					Config: map[string]string{"status": status}, Dependencies: []string{source},
					Links: []inventory.Link{{Relation: "encryption-key", Type: "aws_kms_key", ID: "key"}}}}},
			}}
			r, err := BuildMigration([]inventory.Snapshot{s})
			if err != nil || r.Edges.Len() != edges {
				t.Errorf("%s copy of %s: %d prerequisites, %v", status, source, r.Edges.Len(), err)
			}
		}
	}
}

// Inventories from before typed trust links name a trusted role only by its ARN.
func TestOldTrustReferencesRemain(t *testing.T) {
	const role, provider = "arn:aws:iam::222222222222:role/team/peer", "arn:aws:iam::111111111111:oidc-provider/token.example.com"
	typed := inventory.Link{Relation: "trust_principal", Type: "aws_iam_role", ID: "peer", Account: "222222222222", Region: "global"}
	for _, tc := range []struct {
		name       string
		principals []string
		links      []inventory.Link
		edges      int
	}{
		{"nothing that a scan could show", []string{"ec2.amazonaws.com", "*", "arn:aws:iam::222222222222:root"}, nil, 0},
		{"exact", []string{"ec2.amazonaws.com", role, provider}, nil, 2},
		{"typed", []string{role}, []inventory.Link{typed}, 1},
		{"one typed", []string{role, provider}, []inventory.Link{typed}, 2},
	} {
		s := inventory.Snapshot{Version: 1, Provider: "aws", Region: "global", Account: "111111111111", Collections: []inventory.Collection{
			{Type: "aws_iam_role", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "app", Ownership: "account", Dependencies: tc.principals, Links: tc.links}}},
		}}
		r, err := BuildMigration([]inventory.Snapshot{s})
		if err != nil || r.Edges.Len() != tc.edges {
			t.Errorf("%s: %d prerequisites, %v", tc.name, r.Edges.Len(), err)
		}
	}
}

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
