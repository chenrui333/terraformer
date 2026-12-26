// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// A claim that cannot be resolved qualifies the rows it might mean, owned or
// not. It never changes their classification or owners, and never reaches rows
// it cannot mean.
func TestUnresolvedClaimsQualifyRows(t *testing.T) {
	const (
		target  = "aws_lb_target_group_attachment"
		grant   = "aws_vpc_endpoint_service_allowed_principal"
		bind    = "1:aws:123456789012:us-east-1"
		sibling = "vpce-svc-0fedcba9876543210"
	)
	registration := testGroup + ",10.0.0.1,80"
	attach := func(rest string) string {
		return target + ` "attributes":{"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1"` + rest + `}`
	}
	permission := func(id string) string {
		return grant + ` "attributes":{"id":"` + id + `","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`
	}
	unknown := memberKey(testService, "future-type/*")
	for _, tc := range []struct {
		name, kind, claim string
		proof             string // another claim that does resolve
		rows, unresolved  []string
	}{
		{"port omitted", target, attach(""), "", []string{registration, testGroup + ",10.0.0.1,81", testGroup + ",10.0.0.2,80"}, []string{registration, testGroup + ",10.0.0.1,81"}},
		{"port recorded", target, attach(`,"port":80`), "", []string{registration, testGroup + ",10.0.0.2,80"}, nil},
		{"several zones", target, attach(`,"port":80`), "", []string{registration + ",us-east-1a", registration + ",us-east-1b", testGroup + ",10.0.0.2,80"},
			[]string{registration + ",us-east-1a", registration + ",us-east-1b"}},
		{"another registration", target, attach(`,"port":81`), "", []string{registration}, nil},
		{"another type", "aws_sqs_queue", attach(""), "", []string{"arn:aws:sqs:us-east-1:123456789012:jobs"}, nil},
		{"legacy permission", grant, permission("a-1234"), "", []string{unknown}, []string{unknown}},
		{"unknown permission type", grant, permission("vpce-svc-perm-0"), "", []string{unknown, memberKey(sibling, "future-type/*")}, []string{unknown}},
		{"known permission", grant, permission("vpce-svc-perm-0"), "", []string{unknown, memberKey(testService, "vpc-endpoint/*")}, nil},
		{"port omitted beside an owner", target, attach(""), attach(`,"port":80`), []string{registration, testGroup + ",10.0.0.2,80"}, []string{registration}},
		{"unknown permission beside an owner", grant, permission("vpce-svc-perm-0"), strings.Replace(permission("vpce-svc-perm-1"), `"*"`, `"arn:aws:iam::210987654321:root"`, 1),
			[]string{unknown, memberKey(testService, "vpc-endpoint/arn:aws:iam::210987654321:root")}, []string{unknown, memberKey(testService, "vpc-endpoint/arn:aws:iam::210987654321:root")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identitySnapshot(t, "us-east-1", identityRows(tc.kind, tc.rows...))
			resources := s.Collections[0].Resources
			for i := range resources {
				resources[i].Ownership, resources[i].Evidence = "unknown", nil
			}
			claims := []string{tc.claim}
			if tc.proof != "" {
				claims = append(claims, tc.proof)
			}
			r, err := CompareSnapshot(s, []string{identityState(t, "", claims...)}, []string{bind}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			owned := 0
			for _, f := range r.Findings {
				if f.Item != 0 && f.Status == "managed" && len(f.Owners) == 1 {
					owned++
				}
				if f.Status == "absent" {
					t.Fatalf("claim became absent: %+v", f)
				}
				if f.Item == 0 {
					continue
				}
				id := resources[f.Item-1].ID
				if f.Unresolved != slices.Contains(tc.unresolved, id) {
					t.Errorf("%s: unresolved=%t", id, f.Unresolved)
				}
				if f.Ownership != "unknown" || len(f.Owners) == 0 && f.Status != "unknown_ownership" {
					t.Errorf("changed classification: %+v", f)
				}
			}
			if tc.proof != "" && owned != 1 {
				t.Errorf("lost the proved owner: %+v", r.Findings)
			}
		})
	}
}

func TestUnresolvedClaimsKeepScope(t *testing.T) {
	const target = "aws_lb_target_group_attachment"
	claim := target + ` "attributes":{"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1"}`
	s := identitySnapshot(t, "us-east-1", identityRows(target, testGroup+",10.0.0.1,80"))
	row := &s.Collections[0].Resources[0]
	row.Ownership, row.OwnerAccount, row.Evidence = "external", "210987654321", []string{"foreign-account"}
	// A foreign row keeps its own ARN account to stay a valid observation.
	row.ID = "arn:aws:elasticloadbalancing:us-east-1:210987654321:targetgroup/web/0123456789abcdef,10.0.0.1,80"
	r, err := CompareSnapshot(s, []string{identityState(t, "", claim)}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
	if err != nil || len(r.Findings) != 1 || r.Findings[0].Unresolved || r.Findings[0].Status != "controller_or_external" {
		t.Fatalf("local claim reached a foreign object: %+v, %v", r, err)
	}
}

func TestUnresolvedClaimsReachTheOppositeSide(t *testing.T) {
	const (
		target  = "aws_lb_target_group_attachment"
		grant   = "aws_vpc_endpoint_service_allowed_principal"
		account = "123456789012"
	)
	omitted := target + ` "attributes":{"id":"` + testGroup + `-1","target_group_arn":"` + testGroup + `","target_id":"10.0.0.1"}`
	permission := grant + ` "attributes":{"id":"vpce-svc-perm-0","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`
	unknown, sibling := memberKey(testService, "future-type/*"), memberKey("vpce-svc-0fedcba9876543210", "future-type/*")
	mapping := filepath.Join(t.TempDir(), "mapping.json")
	const workspaces = `{"version":1,"workspaces":[{"state":1,"workspace":"mixed","lineage":"fixture","providers":[
{"provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","account":"` + account + `","region":"eu-west-1"},
{"provider":"provider[\"registry.terraform.io/hashicorp/aws\"].alias","account":"` + account + `","region":"us-east-1"}]}]}`
	if err := os.WriteFile(mapping, []byte(workspaces), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, claim, kind, id string
		account, region       string
		want                  bool
	}{
		{"same scope and type", omitted, target, testGroup + ",10.0.0.1,80", account, "us-east-1", true},
		{"another registration", omitted, target, testGroup + ",10.0.0.2,80", account, "us-east-1", false},
		{"another account", omitted, target, testGroup + ",10.0.0.1,80", "210987654321", "us-east-1", false},
		{"another region", omitted, target, testGroup + ",10.0.0.1,80", account, "us-west-2", false},
		{"another type", omitted, "aws_vpc", "vpc-11111111", account, "us-east-1", false},
		{"same service", permission, grant, unknown, account, "us-east-1", true},
		{"another service", permission, grant, sibling, account, "us-east-1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The state belongs to a review of another region.
			elsewhere := identitySnapshot(t, "eu-west-1", identityRows("aws_vpc"))
			path := identityState(t, ".alias", tc.claim)
			r, err := CompareSnapshot(elsewhere, []string{path}, nil, nil, mapping)
			if err != nil {
				t.Fatal(err)
			}
			col := inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: tc.id, Ownership: "unknown"}}}
			states, ambiguous := r.OutsideClaims(&col)(tc.account, tc.region, tc.id)
			if len(states) != 0 || ambiguous != tc.want {
				t.Errorf("states %v, ambiguous %t, want %t", states, ambiguous, tc.want)
			}
		})
	}
}
