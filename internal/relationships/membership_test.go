// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"slices"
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
			if err != nil || full.Edges.Len() != 3 {
				t.Fatalf("lost topology: %+v, %v", full, err)
			}
			r, err := BuildMigration(inputs)
			if err != nil || r.Edges.Len() != 2 || r.MigrationOrder.Len() != 2 || r.MigrationOrder.Groups()[0].Cycle || r.MigrationOrder.Groups()[1].Cycle {
				t.Fatalf("incorrect migration prerequisites: %+v, %v", r, err)
			}
			if r.MigrationOrder.Groups()[0].Members[0] != "aws/111111111111/us-east-1/aws_rds_cluster/database" || slices.Collect(r.Edges.All())[0].To != "aws/111111111111/us-east-1/aws_rds_cluster_instance/unobserved" {
				t.Fatalf("lost cluster order or unresolved member: %+v", r)
			}
		})
	}
}

// A route table cannot exist without its gateway, while a gateway creates its
// own default table. Only that back-reference leaves the migration order.
func TestTransitDefaultTableReview(t *testing.T) {
	const scope = "aws/111111111111/us-east-1/"
	const gateway = scope + "aws_ec2_transit_gateway/gateway"
	for _, tc := range []struct {
		name, relation, parent string
		tables                 []string
		edges                  int
		cycle                  bool
	}{
		{"association", "default-association", "gateway", []string{"table"}, 1, false},
		{"propagation", "default-propagation", "gateway", []string{"table"}, 1, false},
		{"unobserved table", "default-association", "", nil, 1, false},
		{"table of another gateway", "default-association", "other", []string{"table"}, 2, false},
		{"unrelated relation", "peer", "gateway", []string{"table"}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tables := []inventory.Resource{}
			for _, id := range tc.tables {
				tables = append(tables, inventory.Resource{ID: id, Ownership: "unknown", Links: []inventory.Link{
					{Relation: "gateway", Type: "aws_ec2_transit_gateway", ID: tc.parent, Inferred: true},
				}})
			}
			s := inventory.Snapshot{Version: 1, Provider: "aws", Region: "us-east-1", Account: "111111111111", Collections: []inventory.Collection{
				{Type: "aws_ec2_transit_gateway", Status: inventory.Complete, Resources: []inventory.Resource{
					{ID: "gateway", Ownership: "account", Links: []inventory.Link{
						{Relation: tc.relation, Type: "aws_ec2_transit_gateway_route_table", ID: "table", Account: "111111111111"},
					}},
					{ID: "other", Ownership: "account"},
				}},
				{Type: "aws_ec2_transit_gateway_route_table", Status: inventory.Complete, Resources: tables},
			}}
			if err := s.Normalize(); err != nil {
				t.Fatal(err)
			}
			full, err := Build([]inventory.Snapshot{s}, nil, "", false)
			if err != nil || full.Edges.Len() != 1+len(tc.tables) {
				t.Fatalf("lost topology: %+v, %v", full, err)
			}
			r, err := BuildMigration([]inventory.Snapshot{s})
			if err != nil || r.Edges.Len() != tc.edges || hasCycle(r) != tc.cycle {
				t.Fatalf("incorrect migration prerequisites: %+v, %v", r, err)
			}
			if edges := slices.Collect(r.Edges.All()); tc.edges == 1 && len(tc.tables) == 1 && edges[0].To != gateway {
				t.Fatalf("kept the wrong direction: %+v", edges)
			}
		})
	}
}

func hasCycle(r Report) bool {
	return slices.ContainsFunc(r.MigrationOrder.Groups(), func(g Group) bool { return g.Cycle })
}

func TestMutualGroupsStayCyclic(t *testing.T) {
	group := func(id, peer string) inventory.Resource {
		return inventory.Resource{ID: id, Ownership: "account", Links: []inventory.Link{{Relation: "peer", Type: "aws_security_group", ID: peer}}}
	}
	s := inventory.Snapshot{Version: 1, Provider: "aws", Region: "us-east-1", Account: "111111111111", Collections: []inventory.Collection{
		{Type: "aws_security_group", Status: inventory.Complete, Resources: []inventory.Resource{group("a", "b"), group("b", "a")}},
	}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	r, err := BuildMigration([]inventory.Snapshot{s})
	if err != nil || r.Edges.Len() != 2 || r.MigrationOrder.Len() != 1 || !hasCycle(r) {
		t.Fatalf("mutual references were ordered: %+v, %v", r, err)
	}
}
