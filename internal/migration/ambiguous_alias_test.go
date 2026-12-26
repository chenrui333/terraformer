// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// A state on one side can manage resources in the other side's scope. It must
// not become the owner of several observations that it cannot distinguish.
func TestBilateralAmbiguousAlias(t *testing.T) {
	const account = "111111111111"
	const kind = "aws_lb_target_group_attachment"
	const target = "arn:aws:elasticloadbalancing:us-west-2:111111111111:targetgroup/web/0123456789abcdef,10.0.0.1,80"
	const state = `{"version":4,"lineage":"mixed","resources":[{"mode":"managed","name":"web","type":"aws_lb_target_group_attachment","provider":"provider[\"registry.terraform.io/hashicorp/aws\"].west","instances":[{"attributes":{"id":"` + target + `","target_group_arn":"arn:aws:elasticloadbalancing:us-west-2:111111111111:targetgroup/web/0123456789abcdef","target_id":"10.0.0.1","port":80}}]}]}`
	const mapping = `{"version":1,"workspaces":[{"state":1,"workspace":"mixed","lineage":"mixed","providers":[
{"provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","account":"111111111111","region":"us-east-1"},
{"provider":"provider[\"registry.terraform.io/hashicorp/aws\"].west","account":"111111111111","region":"us-west-2"}]}]}`
	dir := t.TempDir()
	file := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	owner, manifest, empty := file("source.json", state), file("mapping.json", mapping), file("empty.json", `{"version":4,"resources":[]}`)
	snapshot := func(region string, ids ...string) inventory.Snapshot {
		t.Helper()
		c := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{}}
		for _, id := range ids {
			c.Resources = append(c.Resources, inventory.Resource{ID: id, Ownership: "unknown"})
		}
		s := inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: region, Collections: []inventory.Collection{c}}
		if err := s.Normalize(); err != nil {
			t.Fatal(err)
		}
		return s
	}
	graph := func(s inventory.Snapshot) relationships.Report {
		t.Helper()
		g, err := relationships.BuildMigration([]inventory.Snapshot{s})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	for _, tc := range []struct {
		name  string
		zones []string
		owned bool
	}{
		{"one registration", []string{",us-west-2a"}, true},
		{"two zones", []string{",us-west-2a", ",us-west-2b"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids := make([]string, 0, len(tc.zones))
			for _, zone := range tc.zones {
				ids = append(ids, target+zone)
			}
			east, west := snapshot("us-east-1"), snapshot("us-west-2", ids...)
			source, err := adoption.CompareSnapshot(east, []string{owner}, nil, nil, manifest)
			if err != nil {
				t.Fatal(err)
			}
			destination, err := adoption.CompareSnapshot(west, []string{empty}, []string{"1:aws:" + account + ":us-west-2"}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			r, err := Bilateral(east, west, graph(east), graph(west), &source, &destination, comparison.Report{}, "", false)
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range r.Destination.Nodes {
				if n.Type != kind || n.Item == 0 {
					continue
				}
				if slices.Contains(n.Reasons, "other_side_owner") != tc.owned || slices.Contains(n.Reasons, "unsupported") == tc.owned || (len(n.OtherStates) == 1) != tc.owned || !n.Blocked {
					t.Fatalf("wrong claim: %+v", n)
				}
			}
		})
	}
}
