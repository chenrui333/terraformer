// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestCompositeAliasClaim(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "mixed.json")
	const data = `{"version":4,"lineage":"70e4d29d-63ee-4d9c-baf8-78a5ed51caae","resources":[{"mode":"managed","type":"aws_s3_bucket_versioning","name":"logs","provider":"provider[\"registry.terraform.io/hashicorp/aws\"].west","instances":[{"attributes":{"id":"audit-logs,210987654321","bucket":"audit-logs","expected_bucket_owner":"210987654321"}}]}]}`
	if err := os.WriteFile(state, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s := inventory.Snapshot{Version: 1, Provider: "aws", Account: "123456789012", Region: "us-east-1", Collections: []inventory.Collection{{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{}}}}
	r, err := CompareSnapshot(s, []string{state, "testdata/workspaces/application.json"}, nil, nil, "testdata/workspaces/workspaces.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := outsideStates(&r, "210987654321", "us-west-2", "aws_s3_bucket_versioning", "audit-logs"); !slices.Equal(got, []int{1}) {
		t.Fatalf("lost versioning owner: %v", got)
	}
}

func outsideStates(r *Report, account, region, kind, id string) []int {
	col := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: id}}}
	states, _ := r.OutsideClaims(&col)(account, region, id)
	return states
}
