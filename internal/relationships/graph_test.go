// SPDX-License-Identifier: Apache-2.0

package relationships_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestDOTQuotesLabelsAndComments(t *testing.T) {
	const key = "a\";\nother"
	r := relationships.Report{
		Coverage: map[string]string{"scope\nother": "incomplete"},
		Nodes:    relationships.NodesOf(relationships.Node{Key: key, Ownership: `a\N`}),
		Edges:    relationships.ReferencesOf(relationships.Reference{From: key, To: key, Relation: "uses\"\n\\N"}),
	}
	var out strings.Builder
	if err := r.DOT(&out); err != nil {
		t.Fatal(err)
	}
	const want = `digraph inventory {
  // scope\nother: incomplete
  "a\";\nother" [label="a\";\nother\na\\N; dependents=0"];
  "a\";\nother" -> "a\";\nother" [label="uses\"\n\\N", style=solid];
}
`
	if out.String() != want {
		t.Fatal(out.String())
	}
}

func TestGraphScopedSelection(t *testing.T) {
	const owner, participant = "111111111111", "222222222222"
	const id = "vpc/a +%2F"
	const suffix = "/us-east-1/aws_vpc/vpc%2Fa+%2B%252F"
	const canonical, dangling = "aws/" + owner + suffix, "aws/" + participant + suffix
	const subnet = "aws/" + participant + "/us-east-1/aws_subnet/s"
	inputs := []inventory.Snapshot{
		{Version: 1, Provider: "aws", Account: participant, Region: "us-east-1", Collections: []inventory.Collection{
			{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: id, Ownership: "external", OwnerAccount: owner}}},
			{Type: "aws_subnet", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "s", Ownership: "account", Dependencies: []string{id, id}, Links: []inventory.Link{
				{Type: "aws_vpc", ID: id, Relation: "network"},
				{Type: "aws_vpc", ID: id, Relation: "network", Account: owner},
				{Type: "aws_vpc", ID: id, Relation: "network", Account: participant},
			}}}},
		}},
		{Version: 1, Provider: "aws", Account: owner, Region: "us-east-1", Collections: []inventory.Collection{
			{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: id, Ownership: "account"}}},
		}},
	}
	for i := range inputs {
		if err := inputs[i].Normalize(); err != nil {
			t.Fatal(err)
		}
	}
	build := func(root string, reverse bool) relationships.Report {
		t.Helper()
		r, err := relationships.Build(inputs, nil, root, reverse)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := build(subnet, false)
	slices.Reverse(inputs)
	if !reflect.DeepEqual(r, build("", false)) || !slices.Equal(slices.Collect(r.Edges.All()), []relationships.Reference{
		{From: subnet, To: canonical, Relation: "legacy", Inferred: true, CrossAccount: true},
		{From: subnet, To: canonical, Relation: "network", CrossAccount: true},
		{From: subnet, To: dangling, Relation: "network"},
	}) || !slices.Contains(r.Nodes.List(), relationships.Node{Key: canonical, Ownership: "account", Dependents: 1}) {
		t.Fatal(r)
	}
	r = build(dangling, true)
	if len(r.Coverage) != 3 || r.Nodes.Len() != 2 || !slices.Contains(r.Nodes.List(), relationships.Node{Key: dangling, Unresolved: true, Dependents: 1}) ||
		!slices.Equal(slices.Collect(r.Edges.All()), []relationships.Reference{{From: subnet, To: dangling, Relation: "network"}}) ||
		!reflect.DeepEqual(r.MigrationOrder.Groups(), []relationships.Group{{Members: []string{subnet}}}) {
		t.Fatal(r)
	}
}

func TestGraphCycleThroughMissingSecret(t *testing.T) {
	const controller = "ExternalSecret.external-secrets.io"
	const key = "kubernetes/cluster/r/" + controller + "/ns%2Fx"
	s := inventory.Snapshot{Version: 1, Provider: "kubernetes", Account: "cluster", Region: "r", Collections: []inventory.Collection{
		{Type: controller, Status: inventory.Incomplete, Resources: []inventory.Resource{{ID: "ns/x", Ownership: "unknown", Links: []inventory.Link{
			{Type: "Secret", ID: "ns/x", Relation: "target-secret"},
			{Type: "Secret", ID: "ns/x", Relation: "uses"},
		}}}},
	}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	r, err := relationships.Build([]inventory.Snapshot{s}, nil, key, true)
	if err != nil || !reflect.DeepEqual(r.MigrationOrder.Groups(), []relationships.Group{{Members: []string{key}, Cycle: true}}) ||
		!slices.Contains(slices.Collect(r.Edges.All()), relationships.Reference{From: "kubernetes/cluster/r/Secret/ns%2Fx", To: key, Relation: "generated-by", Inferred: true}) {
		t.Fatal(r, err)
	}
}
