// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestAWSJoinedNameCollisions(t *testing.T) {
	type cleaner interface {
		terraformutils.ServiceGenerator
		ParseFilters([]string) error
	}
	for _, tc := range []struct {
		typ, name, first, second string
		service                  func() cleaner
	}{
		{"aws_eks_fargate_profile", "prod-blue-app", "prod:blue-app", "prod-blue:app", func() cleaner { return &EksGenerator{} }},
		{"aws_iam_role_policy", "app_prod_read", "app:prod_read", "app_prod:read", func() cleaner { return &IamGenerator{} }},
		{"aws_iam_user_policy", "app_prod_read", "app:prod_read", "app_prod:read", func() cleaner { return &IamGenerator{} }},
		{"aws_iam_group_policy", "app_prod_read", "app:prod_read", "app_prod:read", func() cleaner { return &IamGenerator{} }},
		{"aws_lambda_alias", "worker_blue_prod", "worker/blue_prod", "worker_blue/prod", func() cleaner { return &LambdaGenerator{} }},
		{"aws_organizations_account", "sandbox", "111111111111", "222222222222", func() cleaner { return &OrganizationGenerator{} }},
		{"aws_organizations_organizational_unit", "prod", "ou-root-11111111", "ou-root-22222222", func() cleaner { return &OrganizationGenerator{} }},
		{"aws_emr_cluster", "etl", "j-1", "j-2", func() cleaner { return &EmrGenerator{} }},
		{"aws_dx_connection", "office", "dxcon-1", "dxcon-2", func() cleaner { return &DirectConnectGenerator{} }},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			clean := func(filters []string, ids ...string) map[string]string {
				g := tc.service()
				var resources []terraformutils.Resource
				for _, id := range ids {
					r := terraformutils.NewResource(id, tc.name, tc.typ, "aws",
						map[string]string{"status": "ACTIVE", "selected": id}, nil, nil)
					resources = append(resources, r)
				}
				resources = append(resources, terraformutils.NewResource("other", "other", tc.typ, "aws",
					map[string]string{"status": "ACTIVE"}, nil, nil))
				g.SetResources(resources)
				if err := g.ParseFilters(filters); err != nil {
					t.Fatal(err)
				}
				g.PostRefreshCleanup()
				addresses := map[string]string{}
				for _, r := range g.GetResources() {
					if r.InstanceInfo.Id != tc.typ+"."+r.ResourceName {
						t.Fatalf("inconsistent address: %s, %s", r.InstanceInfo.Id, r.ResourceName)
					}
					addresses[r.InstanceState.ID] = r.ResourceName
				}
				return addresses
			}
			got, reversed := clean(nil, tc.first, tc.second), clean(nil, tc.second, tc.first)
			if len(got) != 3 || got[tc.first] == got[tc.second] || got["other"] != "tfer--other" {
				t.Fatalf("colliding or changed addresses: %v", got)
			}
			if got[tc.first] != reversed[tc.first] || got[tc.second] != reversed[tc.second] {
				t.Fatalf("address depends on discovery order: %v, %v", got, reversed)
			}
			// The other owner was filtered out, so this isn't a collision.
			filtered := clean([]string{"Name=selected;Value='" + tc.first + "'"}, tc.first, tc.second)
			if len(filtered) != 1 || filtered[tc.first] != "tfer--"+tc.name {
				t.Fatalf("changed a unique address: %v", filtered)
			}
		})
	}
}
