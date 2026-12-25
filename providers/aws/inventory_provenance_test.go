// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/version"
)

func TestInventoryV2VerifiedGlobalScope(t *testing.T) {
	var checks int
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			checks++
			return discoveryXML(200, strings.Replace(inventoryIdentity, "arn:aws:", "arn:aws-cn:", 1))
		}
		return discoveryXML(200, `<ListRolesResponse><ListRolesResult><Roles/><IsTruncated>false</IsTruncated></ListRolesResult></ListRolesResponse>`)
	})
	cfg.Region = "cn-north-1"
	s, err := scanInventoryVersion(t.Context(), cfg, "global", []string{"aws_iam_role"}, inventory.Version2, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := s.Provenance
	if checks != 2 || s.Region != "global" || s.Account != "123456789012" || p == nil || p.Partition != "aws-cn" || p.EndpointRegion != cfg.Region ||
		p.ReadPermissions["aws_iam_role"] != "iam:ListRoles" || p.TerraformerVersion != version.Version || p.StartedAt.IsZero() || p.CompletedAt.Before(p.StartedAt) {
		t.Fatalf("lost caller or collection evidence: %+v, checks=%d", p, checks)
	}
	if version.GitCommit == "unknown" && p.SourceCommit != "" || version.GitCommit != "unknown" && p.SourceCommit != version.GitCommit {
		t.Fatalf("incorrect build provenance: %q", p.SourceCommit)
	}
}
