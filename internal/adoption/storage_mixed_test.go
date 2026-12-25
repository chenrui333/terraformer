// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestStorageRegionalMappingWithIAM(t *testing.T) {
	const state = `{"version":4,"lineage":"data","resources":[
{"mode":"managed","type":"aws_iam_role","name":"audit","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"audit","arn":"arn:aws:iam::123456789012:role/audit"}}]},
{"mode":"managed","type":"aws_rds_global_cluster","name":"orders","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"orders","region":"us-east-1","arn":"arn:aws:rds::123456789012:global-cluster:orders"}}]}]}`
	const mapping = `{"version":1,"workspaces":[{"state":1,"workspace":"data","lineage":"data","providers":[{"provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","account":"123456789012","region":"us-east-1"}]}]}`
	dir := t.TempDir()
	path, manifest := filepath.Join(dir, "state.json"), filepath.Join(dir, "map.json")
	if err := os.WriteFile(path, []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(mapping), 0600); err != nil {
		t.Fatal(err)
	}
	s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: "global",
		Collections: []inventory.Collection{{Type: "aws_rds_global_cluster", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "orders", Ownership: "unknown"}}}}}
	r, err := CompareSnapshot(s, []string{path}, nil, nil, manifest)
	if err != nil || r.OutOfScope != 1 || len(r.Findings) != 1 || r.Findings[0].Status != "managed" || r.Findings[0].Type != "aws_rds_global_cluster" {
		t.Fatalf("global storage review lost its owner or included IAM: %+v, %v", r, err)
	}
	s.Collections = append(s.Collections, inventory.Collection{Type: "aws_iam_role", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "audit", Ownership: "account"}}})
	if _, err := CompareSnapshot(s, []string{path}, nil, nil, manifest); err == nil {
		t.Fatal("regional binding authorized an IAM review")
	}
}
