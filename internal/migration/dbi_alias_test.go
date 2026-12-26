// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestOppositeClusterMemberDBI(t *testing.T) {
	const dbi = "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	const account = "111111111111"
	const member = `{"version":4,"lineage":"mixed","resources":[{"mode":"managed","name":"reader","type":"aws_rds_cluster_instance","provider":"provider[\"registry.terraform.io/hashicorp/aws\"].west","instances":[{"attributes":{"id":"reader","dbi_resource_id":"db-ABCDEFGHIJKLMNOPQRSTUVWXYZ","arn":"arn:aws:rds:us-west-2:111111111111:db:reader"}}]}]}`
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
	manifest := file("mapping.json", mapping)
	states := []string{file("source.json", member)}
	east := inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: "us-east-1", Collections: []inventory.Collection{
		{Type: "aws_db_instance", Status: inventory.Complete, Resources: []inventory.Resource{}},
		{Type: "aws_rds_cluster_instance", Status: inventory.Complete, Resources: []inventory.Resource{}},
	}}
	west := inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: "us-west-2", Collections: []inventory.Collection{
		{Type: "aws_db_instance", Status: inventory.Complete, Resources: []inventory.Resource{{ID: dbi, Ownership: "account"}}},
	}}
	source, err := adoption.CompareSnapshot(east, states, nil, nil, manifest)
	if err != nil {
		t.Fatal(err)
	}
	if source.OutOfScope != 1 || !slices.Equal(outsideStates(&source, account, west.Region, "aws_rds_cluster_instance", "reader"), []int{1}) || len(outsideStates(&source, account, east.Region, "aws_db_instance", dbi)) != 0 {
		t.Fatal("alias must retain its member scope and count once")
	}
	target, err := adoption.CompareSnapshot(west, []string{file("target.json", strings.Replace(member, "mixed", "destination", 1))}, []string{"1:aws:" + account + ":" + west.Region}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	graph := func(s inventory.Snapshot) relationships.Report {
		t.Helper()
		g, err := relationships.BuildMigration([]inventory.Snapshot{s})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	r, err := Bilateral(east, west, graph(east), graph(west), &source, &target, comparison.Report{}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	n := r.Destination.Nodes[0]
	// Incomplete source coverage takes precedence over destination conflicts.
	if r.ExitCode != 3 || !slices.Contains(r.Reasons, "state_out_of_scope") || r.Destination.ExitCode != 6 ||
		!n.Blocked || !slices.Equal(n.OtherStates, []int{1}) || !slices.Contains(n.Reasons, "cross_state_conflict") {
		t.Fatalf("lost opposite DBI owner: exit %d, node %+v", r.ExitCode, n)
	}
	bad := file("conflicting.json", strings.Replace(member, "us-west-2", "us-east-1", 1))
	if _, err := adoption.CompareSnapshot(east, []string{bad}, nil, nil, manifest); err == nil {
		t.Fatal("accepted DBI from a conflicting ARN")
	}
	east.Collections = east.Collections[1:]
	unverified, err := adoption.CompareSnapshot(east, states, nil, nil, manifest)
	if err != nil || len(outsideStates(&unverified, account, west.Region, "aws_db_instance", dbi)) != 0 {
		t.Fatalf("member-only scan must not claim an unverified DBI: %v", err)
	}
}

func outsideStates(r *adoption.Report, account, region, kind, id string) []int {
	col := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: id}}}
	states, _ := r.OutsideClaims(&col)(account, region, id)
	return states
}
