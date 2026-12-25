// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestAuroraMembershipReview(t *testing.T) {
	for _, relation := range []string{"member", "writer", "reader"} {
		t.Run(relation, func(t *testing.T) {
			cluster := inventory.Resource{ID: "database", Ownership: "account", Links: []inventory.Link{
				{Relation: relation, Type: "aws_rds_cluster_instance", ID: "observed"},
				{Relation: relation, Type: "aws_rds_cluster_instance", ID: "unobserved"},
			}}
			instance := inventory.Resource{ID: "observed", Ownership: "account", Links: []inventory.Link{
				{Relation: "cluster", Type: "aws_rds_cluster", ID: cluster.ID},
			}}
			s := inventory.Snapshot{Version: 1, Provider: "aws", Region: "us-east-1", Account: "111111111111", Collections: []inventory.Collection{
				{Type: "aws_rds_cluster", Status: inventory.Complete, Resources: []inventory.Resource{cluster}},
				{Type: "aws_rds_cluster_instance", Status: inventory.Incomplete, Resources: []inventory.Resource{instance}},
			}}
			if err := s.Normalize(); err != nil {
				t.Fatal(err)
			}
			inputs := []inventory.Snapshot{s}
			full, err := Build(inputs, nil, "", false)
			if err != nil || len(full.Edges) != 3 {
				t.Fatalf("lost topology: %+v, %v", full, err)
			}
			r, err := BuildMigration(inputs)
			if err != nil || len(r.Edges) != 2 || len(r.MigrationOrder) != 2 || r.MigrationOrder[0].Cycle || r.MigrationOrder[1].Cycle {
				t.Fatalf("incorrect migration prerequisites: %+v, %v", r, err)
			}
			if r.MigrationOrder[0].Members[0] != "aws/111111111111/us-east-1/aws_rds_cluster/database" || r.Edges[0].To != "aws/111111111111/us-east-1/aws_rds_cluster_instance/unobserved" {
				t.Fatalf("lost cluster order or unresolved member: %+v", r)
			}
		})
	}
}
