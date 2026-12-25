// SPDX-License-Identifier: Apache-2.0

package relationships_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestSharedRelativeTargets(t *testing.T) {
	const owner, participant = "111111111111", "222222222222"
	const ownerPrefix = "aws/" + owner + "/us-east-1/"
	const participantPrefix = "aws/" + participant + "/us-east-1/"
	view := func(account string) inventory.Snapshot {
		subnet := inventory.Resource{ID: "subnet", Ownership: "account", Dependencies: []string{"vpc"}}
		route := inventory.Resource{ID: "route", Ownership: "account", Links: []inventory.Link{{
			ID: "pl", Type: "aws_ec2_managed_prefix_list", Relation: "destination", Inferred: true,
		}}}
		vpc := inventory.Collection{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "vpc", Ownership: "account"}}}
		if account == participant {
			subnet.OwnerAccount, route.OwnerAccount = owner, owner
			subnet.Ownership, route.Ownership = "external", "external"
			vpc.Status, vpc.Resources = inventory.Denied, []inventory.Resource{}
		}
		return inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: "us-east-1", Collections: []inventory.Collection{
			{Type: "aws_route_table", Status: inventory.Complete, Resources: []inventory.Resource{route}},
			{Type: "aws_subnet", Status: inventory.Complete, Resources: []inventory.Resource{subnet}}, vpc,
			{Type: "aws_ec2_managed_prefix_list", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "pl", Ownership: "external", Evidence: []string{"provider-managed"}}}},
		}}
	}
	build := func(wantErr bool, inputs ...inventory.Snapshot) relationships.Report {
		t.Helper()
		for i := range inputs {
			if err := inputs[i].Normalize(); err != nil {
				t.Fatal(err)
			}
		}
		r, err := relationships.Build(inputs, nil, "", false)
		if (err != nil) != wantErr {
			t.Fatalf("report=%v err=%v", r, err)
		}
		return r
	}
	{
		r := build(false, view(owner), view(participant))
		if !reflect.DeepEqual(r, build(false, view(participant), view(owner))) || len(r.Nodes) != 5 ||
			r.Coverage[participantPrefix+"aws_vpc"] != inventory.Denied || !slices.Equal(r.Edges, []relationships.Reference{
			{From: ownerPrefix + "aws_route_table/route", To: ownerPrefix + "aws_ec2_managed_prefix_list/pl", Relation: "destination", Inferred: true},
			{From: ownerPrefix + "aws_subnet/subnet", To: ownerPrefix + "aws_vpc/vpc", Relation: "legacy", Inferred: true},
		}) {
			t.Fatal(r)
		}
	}
	r := build(false, view(participant))
	if !slices.Contains(r.Nodes, relationships.Node{Key: participantPrefix + "aws_vpc/vpc", Unresolved: true, Dependents: 1}) {
		t.Fatal(r)
	}
	for _, conflict := range []func(*inventory.Snapshot){
		func(s *inventory.Snapshot) { s.Collections[0].Resources[0].Links[0].Account = participant },
		func(s *inventory.Snapshot) { s.Collections[1].Resources[0].Dependencies[0] = "other" },
		func(s *inventory.Snapshot) {
			s.Collections[2] = inventory.Collection{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "vpc", Ownership: "account"}}}
		},
		func(s *inventory.Snapshot) { s.Collections[3].Resources[0].OwnerAccount = "333333333333" },
	} {
		p := view(participant)
		conflict(&p)
		build(true, p, view(owner))
	}
}
