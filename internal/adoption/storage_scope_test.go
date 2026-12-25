// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestGlobalStorageManagementRegion(t *testing.T) {
	const account = "123456789012"
	const state = `{"version":4,"lineage":"storage","resources":[{"mode":"managed","type":%q,"name":"orders","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":%q,"region":%q,"arn":%q},"identity":{"region":%q}}]}]}`
	const mapping = `{"version":1,"workspaces":[{"state":1,"workspace":"data","lineage":"storage","providers":[{"provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","account":"123456789012","region":%q}]}]}`
	for _, resource := range []struct{ kind, id, arn string }{
		{"aws_rds_global_cluster", "orders", "arn:aws:rds::123456789012:global-cluster:orders"},
		{"aws_elasticache_global_replication_group", "abcde-orders", "arn:aws:elasticache::123456789012:globalreplicationgroup:abcde-orders"},
	} {
		s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: account, Region: "global",
			Collections: []inventory.Collection{{Type: resource.kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: resource.id, Ownership: "unknown"}}}}}
		for _, tc := range []struct {
			name, region, identity, mapped, arn string
			wantErr                             bool
		}{
			{"global binding", "us-east-1", "", "", resource.arn, false},
			{"mapped provider", "eu-west-1", "eu-west-1", "eu-west-1", resource.arn, false},
			{"identity only", "", "us-east-1", "", resource.arn, false},
			{"legacy state", "", "", "", resource.arn, false},
			{"bound without ARN", "us-east-1", "", "", "", false},
			{"provider mismatch", "us-east-1", "", "eu-west-1", resource.arn, true},
			{"conflicting regions", "us-east-1", "eu-west-1", "", resource.arn, true},
			{"partition mismatch", "cn-north-1", "", "", resource.arn, true},
			{"invalid region", "bogus", "", "", resource.arn, true},
			{"wrong object", "us-east-1", "", "", resource.arn + "-other", true},
			{"wrong service", "us-east-1", "", "", "arn:aws:iam::123456789012:role/orders", true},
			{"wrong account", "us-east-1", "", "", "arn:aws:rds::222222222222:global-cluster:orders", true},
		} {
			t.Run(resource.kind+"/"+tc.name, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "state.json")
				if err := os.WriteFile(path, []byte(fmt.Sprintf(state, resource.kind, resource.id, tc.region, tc.arn, tc.identity)), 0600); err != nil {
					t.Fatal(err)
				}
				bindings := []string{"1:aws:" + account + ":global"}
				var manifest string
				if tc.mapped != "" {
					manifest = filepath.Join(dir, "mapping.json")
					if err := os.WriteFile(manifest, []byte(fmt.Sprintf(mapping, tc.mapped)), 0600); err != nil {
						t.Fatal(err)
					}
					bindings = nil
				}
				r, err := CompareSnapshot(s, []string{path}, bindings, nil, manifest)
				if tc.wantErr {
					if err == nil {
						t.Fatal("accepted conflicting management scope")
					}
					return
				}
				if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "managed" || len(r.Findings[0].Owners) != 1 || r.Findings[0].Owners[0].Address != resource.kind+".orders" {
					t.Fatalf("global owner not matched: %+v, %v", r, err)
				}
			})
		}
	}
}
