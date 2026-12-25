// SPDX-License-Identifier: Apache-2.0

package adoption

import "testing"

func TestCatalogMatchingDoesNotAuthorizeBlocks(t *testing.T) {
	const fixtures = "testdata/workspaces/"
	states := []string{fixtures + "platform.json", fixtures + "application.json"}
	r, err := Compare(fixtures+"east.json", states, nil, []string{
		"2:aws_s3_bucket.audit=example-audit-logs",
		"2:aws_eks_cluster.new=example-prod",
	}, fixtures+"workspaces.json")
	if err != nil {
		t.Fatal(err)
	}
	var audit, cluster bool
	for _, f := range r.Findings {
		if f.TargetState == 0 {
			continue
		}
		if f.Block != "" || f.Withheld != "state_matching_only" {
			t.Fatalf("unreviewed catalog proposal: %+v", f)
		}
		switch f.Type {
		case "aws_s3_bucket":
			// This bucket's display name matches a different bucket's state ID.
			audit = f.Status == "unmanaged" && len(f.Owners) == 0
		case "aws_eks_cluster":
			cluster = f.Status == "managed" && len(f.Owners) == 1 && f.Owners[0].Workspace == "application"
		}
	}
	if !audit || !cluster {
		t.Fatalf("incorrect catalog ownership: %+v", r.Findings)
	}
}
