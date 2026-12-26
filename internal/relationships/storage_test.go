// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestStorageMembershipMigration(t *testing.T) {
	const region = "us-east-1"
	const account = "123456789012"
	for _, tc := range []struct {
		parent, child, scope, role, back, keep string
	}{
		{"aws_elasticache_replication_group", "aws_elasticache_cluster", region, "member", "replication-group", "replication-group"},
		{"aws_rds_global_cluster", "aws_rds_cluster", "global", "writer", "global-cluster", "global-cluster"},
		{"aws_rds_global_cluster", "aws_rds_cluster", "global", "reader", "global-cluster", "global-cluster"},
		{"aws_elasticache_global_replication_group", "aws_elasticache_replication_group", "global", "primary", "global-group", "primary"},
		{"aws_elasticache_global_replication_group", "aws_elasticache_replication_group", "global", "secondary", "global-group", "global-group"},
	} {
		t.Run(tc.parent+"/"+tc.role, func(t *testing.T) {
			parent := inventory.Resource{ID: "group", Ownership: "unknown", Links: []inventory.Link{
				{Relation: tc.role, Type: tc.child, ID: "orders", Account: account, Region: region},
				{Relation: tc.role, Type: tc.child, ID: "missing", Account: account, Region: region},
			}}
			child := inventory.Resource{ID: "orders", Ownership: "unknown", Links: []inventory.Link{
				{Relation: tc.back, Type: tc.parent, ID: "group", Region: tc.scope},
			}}
			snapshots := []inventory.Snapshot{{Version: 1, Provider: "aws", Region: region, Account: account,
				Collections: []inventory.Collection{{Type: tc.child, Status: inventory.Complete, Resources: []inventory.Resource{child}}}}}
			collection := inventory.Collection{Type: tc.parent, Status: inventory.Complete, Resources: []inventory.Resource{parent}}
			if tc.scope == region {
				snapshots[0].Collections = append(snapshots[0].Collections, collection)
			} else {
				snapshots = append(snapshots, inventory.Snapshot{Version: 1, Provider: "aws", Region: tc.scope, Account: account, Collections: []inventory.Collection{collection}})
			}
			for i := range snapshots {
				if err := snapshots[i].Normalize(); err != nil {
					t.Fatal(err)
				}
			}
			full, err := Build(snapshots, nil, "", false)
			if err != nil || full.Edges.Len() != 3 {
				t.Fatalf("lost inventory relationships: %+v, %v", full, err)
			}
			r, err := BuildMigration(snapshots)
			if err != nil || r.Edges.Len() != 2 || r.MigrationOrder.Len() != 2 {
				t.Fatalf("membership caused a migration cycle: %+v, %v", r, err)
			}
			for edge := range r.Edges.All() {
				if edge.To != "aws/"+account+"/"+region+"/"+tc.child+"/missing" && edge.Relation != tc.keep {
					t.Fatalf("wrong prerequisite retained: %+v", edge)
				}
			}
		})
	}
}
