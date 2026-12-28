// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func reviewStages(t *testing.T, snapshots ...inventory.Snapshot) Report {
	t.Helper()
	for i := range snapshots {
		if err := snapshots[i].Normalize(); err != nil {
			t.Fatal(err)
		}
	}
	graph, err := relationships.BuildMigration(snapshots)
	if err != nil {
		t.Fatal(err)
	}
	var owners adoption.Report
	for _, c := range snapshots[0].Collections {
		for i := range c.Resources {
			owners.Findings = append(owners.Findings, adoption.Finding{Type: c.Type, Item: i + 1, Coverage: inventory.Complete, Status: "managed", Owners: []adoption.Owner{{State: 1}}})
		}
	}
	r, err := Review(snapshots[0], graph, &owners, comparison.Report{}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMigrationReaderDependencies(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{"aws_subnet", "aws_vpc"}, {"aws_security_group", "aws_vpc"}, {"aws_db_instance", "aws_rds_cluster"},
	} {
		t.Run(tc.from, func(t *testing.T) {
			s := inventory.Snapshot{Version: 1, Provider: "aws", Account: "111111111111", Region: "us-east-1", Collections: []inventory.Collection{
				{Type: tc.from, Status: inventory.Complete, Resources: []inventory.Resource{{ID: "consumer", Ownership: "account", Dependencies: []string{"target"}}}},
				{Type: tc.to, Status: inventory.Complete, Resources: []inventory.Resource{{ID: "target", Ownership: "account"}}},
			}}
			r := reviewStages(t, s)
			if r.ExitCode != 0 || len(r.Edges) != 1 || r.Edges[0].Inferred || r.Nodes[r.Edges[0].From-1].Stage != 2 {
				t.Errorf("resolved reader dependency: %+v", r)
			}
			consumer := &s.Collections[0].Resources[0]
			consumer.Dependencies = []string{"absent"}
			r = reviewStages(t, s)
			if r.ExitCode != 3 || !slices.Contains(r.Reasons, "missing_dependency") || !r.Edges[0].Inferred {
				t.Fatal(r)
			}
			consumer.Dependencies = []string{"target", "other"}
			s.Collections[1].Resources = append(s.Collections[1].Resources, inventory.Resource{ID: "other", Ownership: "account"})
			r = reviewStages(t, s)
			if r.ExitCode != 3 || !slices.Contains(r.Reasons, "inferred_dependency") {
				t.Fatal("multiple scalar targets presented as exact", r)
			}
			consumer.Dependencies = nil
			consumer.Links = []inventory.Link{{Type: tc.to, ID: "target", Relation: "legacy", Inferred: true}}
			r = reviewStages(t, s)
			if r.ExitCode != 3 || !slices.Contains(r.Reasons, "inferred_dependency") {
				t.Fatal("a typed inferred link was promoted by its label", r)
			}
		})
	}
}

func TestMigrationIAMPrincipals(t *testing.T) {
	const account = "111111111111"
	s := inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: "global", Collections: []inventory.Collection{
		{Type: "aws_iam_role", Status: inventory.Complete, Resources: []inventory.Resource{
			{ID: "app", Ownership: "account", Dependencies: []string{"ec2.amazonaws.com", "arn:aws:iam::111111111111:role/team/peer"}, Links: []inventory.Link{{Type: "aws_iam_role", Relation: "trust_principal", Account: account, Region: "global", ID: "peer"}}},
			{ID: "peer", Ownership: "account"},
		}},
	}}
	r := reviewStages(t, s)
	if r.ExitCode != 0 || len(r.Nodes) != 2 || !slices.Equal(r.Edges, []Edge{{From: 1, To: 2}}) || r.Nodes[0].Stage != 2 {
		t.Errorf("literal principals duplicated typed trust: %+v", r)
	}
	ordinary, err := relationships.Build([]inventory.Snapshot{s}, nil, "", false)
	if err != nil || ordinary.Edges.Len() != 3 || ordinary.Nodes.Len() != 4 {
		t.Fatal("graph lost legacy principals", ordinary, err)
	}
	regional := inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: "us-east-1", Collections: []inventory.Collection{
		{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "vpc", Ownership: "account"}}},
	}}
	// The same holds for roles that only support a regional review. A service
	// principal is not a resource that another inventory could show.
	r = reviewStages(t, regional, s)
	if r.ExitCode != 0 || len(r.Nodes) != 3 || len(r.Edges) != 1 {
		t.Fatal("trust of context roles looks like missing evidence", r)
	}
	s.Collections[0].Resources = s.Collections[0].Resources[:1]
	r = reviewStages(t, s)
	if r.ExitCode != 3 || !slices.Contains(r.Reasons, "missing_dependency") || len(r.Edges) != 1 {
		t.Fatal("lost missing typed trust target", r)
	}
}

func TestMigrationDepthThroughOmittedSecret(t *testing.T) {
	const controller = "ExternalSecret.external-secrets.io"
	const prefix = "kubernetes/cluster/r/"
	collection := func(kind string, links ...inventory.Link) inventory.Collection {
		return inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: "ns/x", Ownership: "unknown", Links: links}}}
	}
	cluster := inventory.Snapshot{Version: 1, Provider: "kubernetes", Account: "cluster", Region: "r", Collections: []inventory.Collection{
		collection("Deployment.apps", inventory.Link{Type: "Secret", ID: "ns/x", Relation: "uses"}),
		collection(controller, inventory.Link{Type: "Secret", ID: "ns/x", Relation: "target-secret"}, inventory.Link{Type: "SecretStore", ID: "ns/x", Relation: "store"}),
		collection("SecretStore"),
	}}
	source := inventory.Snapshot{Version: 1, Provider: "aws", Account: "111111111111", Region: "us-east-1", Collections: []inventory.Collection{
		{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "vpc", Ownership: "account"}}},
	}}
	r := reviewStages(t, source, cluster)
	if r.ExitCode != 3 || !slices.Contains(r.Reasons, "missing_dependency") || !slices.Contains(r.Reasons, "inferred_dependency") {
		t.Fatal(r)
	}
	for kind, stage := range map[string]int{"Deployment.apps": 3, "Secret": 0, controller: 2, "SecretStore": 1} {
		if !slices.ContainsFunc(r.Nodes, func(n Node) bool { return n.Key == prefix+kind+"/ns%2Fx" && n.Stage == stage && n.Blocked }) {
			t.Fatalf("expected %s at stage %d: %+v", kind, stage, r.Nodes)
		}
	}
}
