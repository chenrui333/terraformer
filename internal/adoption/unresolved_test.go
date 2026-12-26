// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"slices"
	"testing"
)

// A claim that cannot be resolved qualifies the rows it might mean. It never
// changes their classification, and never reaches rows it cannot mean.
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
		rows, unresolved  []string
	}{
		{"port omitted", target, attach(""), []string{registration, testGroup + ",10.0.0.2,80"}, []string{registration, testGroup + ",10.0.0.2,80"}},
		{"port recorded", target, attach(`,"port":80`), []string{registration, testGroup + ",10.0.0.2,80"}, nil},
		{"several zones", target, attach(`,"port":80`), []string{registration + ",us-east-1a", registration + ",us-east-1b", testGroup + ",10.0.0.2,80"},
			[]string{registration + ",us-east-1a", registration + ",us-east-1b"}},
		{"another registration", target, attach(`,"port":81`), []string{registration}, nil},
		{"another type", "aws_sqs_queue", attach(""), []string{"arn:aws:sqs:us-east-1:123456789012:jobs"}, nil},
		{"legacy permission", grant, permission("a-1234"), []string{unknown}, []string{unknown}},
		{"unknown permission type", grant, permission("vpce-svc-perm-0"), []string{unknown, memberKey(sibling, "future-type/*")}, []string{unknown}},
		{"known permission", grant, permission("vpce-svc-perm-0"), []string{unknown, memberKey(testService, "vpc-endpoint/*")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identitySnapshot(t, "us-east-1", identityRows(tc.kind, tc.rows...))
			resources := s.Collections[0].Resources
			for i := range resources {
				resources[i].Ownership, resources[i].Evidence = "unknown", nil
			}
			r, err := CompareSnapshot(s, []string{identityState(t, "", tc.claim)}, []string{bind}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range r.Findings {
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
