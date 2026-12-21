// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestRouteTableInlineTargets(t *testing.T) {
	table := terraformutils.NewSimpleResource("rtb-1", "private", "aws_route_table", "aws", nil)
	route := map[string]interface{}{"cidr_block": "", "ipv6_cidr_block": "::/0", "gateway_id": "", "egress_only_gateway_id": "eigw-1"}
	table.Item = map[string]interface{}{"route": []interface{}{route}}
	var g RouteTableGenerator
	g.Resources = []terraformutils.Resource{table}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"cidr_block", "gateway_id"} {
		if value, ok := route[field]; !ok || value != nil {
			t.Errorf("expected explicit null for %s: %v", field, route)
		}
	}
	if route["ipv6_cidr_block"] != "::/0" || route["egress_only_gateway_id"] != "eigw-1" {
		t.Fatalf("lost IPv6 route: %v", route)
	}
}

func TestRouteTableAssociationNilMain(t *testing.T) {
	g := RouteTableGenerator{}
	tables := []types.RouteTable{
		{
			RouteTableId: aws.String("rtb-456"),
			VpcId:        aws.String("vpc-abc"),
			Associations: []types.RouteTableAssociation{
				{
					RouteTableAssociationId: aws.String("rtbassoc-nil"),
					Main:                    nil,
					SubnetId:                aws.String("subnet-123"),
				},
				{
					RouteTableAssociationId: aws.String("rtbassoc-false"),
					Main:                    aws.Bool(false),
					SubnetId:                aws.String("subnet-789"),
				},
				{
					RouteTableAssociationId: aws.String("rtbassoc-main"),
					Main:                    aws.Bool(true),
				},
				{
					RouteTableAssociationId: aws.String("rtbassoc-removing"),
					SubnetId:                aws.String("subnet-456"),
					AssociationState:        &types.RouteTableAssociationState{State: types.RouteTableAssociationStateCodeDisassociating},
				},
			},
		},
	}

	resources := g.createResourcesFromTables(tables)

	// Only the table and its two stable, explicit subnet associations are manageable.
	if len(resources) != 3 {
		t.Fatalf("expected 3 resources, got %d", len(resources))
	}
	if resources[0].InstanceInfo.Type != "aws_route_table" {
		t.Errorf("expected aws_route_table, got %s", resources[0].InstanceInfo.Type)
	}
	if resources[1].InstanceInfo.Type != "aws_route_table_association" {
		t.Errorf("expected aws_route_table_association for nil Main, got %s", resources[1].InstanceInfo.Type)
	}
	if resources[2].InstanceInfo.Type != "aws_route_table_association" {
		t.Errorf("expected aws_route_table_association for false Main, got %s", resources[2].InstanceInfo.Type)
	}
	if resources[1].InstanceState.ID != "rtbassoc-nil" || resources[2].InstanceState.ID != "rtbassoc-false" {
		t.Fatal("lost explicit subnet association IDs")
	}
}

func TestRouteTableGatewayAssociation(t *testing.T) {
	g := RouteTableGenerator{}
	tables := []types.RouteTable{
		{
			RouteTableId: aws.String("rtb-100"),
			Associations: []types.RouteTableAssociation{
				{
					RouteTableAssociationId: aws.String("rtbassoc-gw"),
					Main:                    aws.Bool(false),
					GatewayId:               aws.String("igw-999"),
				},
			},
		},
	}

	resources := g.createResourcesFromTables(tables)

	// 1 route table + 1 gateway assoc
	if len(resources) != 2 {
		t.Fatalf("expected 2 resources, got %d", len(resources))
	}
	if resources[1].InstanceInfo.Type != "aws_route_table_association" {
		t.Errorf("expected aws_route_table_association, got %s", resources[1].InstanceInfo.Type)
	}
	if resources[1].InstanceState.Attributes["gateway_id"] != "igw-999" {
		t.Errorf("expected gateway_id=igw-999, got %s", resources[1].InstanceState.Attributes["gateway_id"])
	}
}
