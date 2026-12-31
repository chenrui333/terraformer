// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"strings"
	"testing"
)

const compositeState = `{"version":4,"resources":[{"mode":"managed","type":%q,"name":"old","provider":"provider[\"registry.terraform.io/hashicorp/aws\"].east","instances":[{%s}]}]}`
const compositeInventory = `{"version":1,"provider":"aws","account":"123456789012","region":%q,"collections":[{"type":%q,"status":"complete","resources":[{"id":%q,"ownership":"account"%s}]}]}`

func TestAdoptCompositeOwners(t *testing.T) {
	const region = "us-east-1"
	const table = "tgw-rtb-0123456789abcdef0"
	const attachment = "tgw-attach-0123456789abcdef0"
	const share = "arn:aws:ram:us-east-1:123456789012:resource-share/12345678-1234-1234-1234-123456789abc"
	const subnet = "arn:aws:ec2:us-east-1:123456789012:subnet/subnet-12345678"
	const schedule = "arn:aws:autoscaling:us-east-1:123456789012:scheduledUpdateGroupAction:uuid:autoScalingGroupName/blue:scheduledActionName/night"
	const task = "arn:aws:ecs:us-east-1:123456789012:task-definition/worker:2"
	const policy = "arn:aws:iam::aws:policy/team/Audit"
	for _, tc := range []struct{ kind, scope, key, attrs string }{
		{"aws_ec2_transit_gateway_route", region, table + "/2001:db8::/32", `"id":"` + table + `_2001:db8::/32","transit_gateway_route_table_id":"` + table + `","destination_cidr_block":"2001:db8::/32"`},
		{"aws_ec2_transit_gateway_route_table_association", region, table + "/" + attachment, `"id":"` + table + `_` + attachment + `"`},
		{"aws_ec2_transit_gateway_route_table_propagation", region, table + "/" + attachment, `"id":"` + table + `_` + attachment + `"`},
		{"aws_s3_bucket_versioning", region, "audit-logs", `"id":"audit-logs,123456789012","bucket":"audit-logs","expected_bucket_owner":"123456789012"`},
		{"aws_s3_bucket_server_side_encryption_configuration", region, "audit-logs", `"id":"audit-logs","bucket":"audit-logs"`},
		{"aws_iam_role_policy_attachment", "global", "App/" + policy, `"id":"app/` + policy + `","role":"app","policy_arn":"` + policy + `"`},
		{"aws_iam_user_policy_attachment", "global", "App/" + policy, `"id":"App/` + policy + `","user":"App","policy_arn":"` + policy + `"`},
		{"aws_iam_group_policy_attachment", "global", "App/" + policy, `"id":"App-` + policy + `","group":"App","policy_arn":"` + policy + `"`},
		{"aws_iam_group_policy_attachment", "global", "App/" + policy, `"id":"App-2026070112345600000000000a","group":"App","policy_arn":"` + policy + `"`},
		{"aws_ram_principal_association", region, share + "/fbc809103c8e6620641bab4ff052a20ff1cfff5fed8852f8ecc146657a0ba707", `"id":"` + share + `,210987654321","principal":"210987654321"`},
		{"aws_ram_resource_association", region, share + "/b35c75e2ab925777eef86d8b9451abae024d74a5eb348bf22906f5f8e5d39be1", `"id":"` + share + `,` + subnet + `","resource_arn":"` + subnet + `"`},
		{"aws_route53_record", "global", "Z123/www.example.org/A/16477688c0e00699c6cfa4497a3612d7e83c532062b64b250fed8908128ed548", `"id":"Z123_www.example.org_A_blue","zone_id":"Z123","name":"www.example.org","fqdn":"www.example.org","type":"A","set_identifier":"blue"`},
		{"aws_autoscaling_schedule", region, schedule, `"id":"night","autoscaling_group_name":"blue","scheduled_action_name":"night","arn":"` + schedule + `"`},
		{"aws_ecs_task_definition", region, task, `"id":"worker","family":"worker","revision":2,"arn":"` + task + `"`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			inv := adoptFile(t, fmt.Sprintf(compositeInventory, tc.scope, tc.kind, tc.key, ""))
			state := adoptFile(t, fmt.Sprintf(compositeState, tc.kind, `"attributes":{`+tc.attrs+`}`))
			r := readAdoption(t, "--inventory", inv, "--state", state, "--bind", "1:aws:123456789012:"+tc.scope, "--target", "1:"+tc.kind+".new="+tc.key)
			if r.Unsupported != 0 || len(r.Findings) != 1 || r.Findings[0].Status != "managed" || r.Findings[0].Withheld != "state_matching_only" || r.Findings[0].Block != "" {
				t.Fatalf("wrong composite match: %+v", r)
			}
		})
	}
}

func TestAdoptCompositeGaps(t *testing.T) {
	const task = "arn:aws:ecs:us-east-1:123456789012:task-definition/worker:2"
	for _, tc := range []struct{ kind, stateType, key, attrs string }{
		{"aws_lb_target_group_attachment", "aws_alb_target_group_attachment", "resolved-target", `"id":"resolved-target"`},
		{"aws_vpc_endpoint_service_allowed_principal", "aws_vpc_endpoint_service_allowed_principal", "permission", `"id":"permission"`},
		{"aws_ecs_task_definition", "aws_ecs_task_definition", task, `"id":"worker","family":"worker","revision":2,"track_latest":true,"arn":"` + task + `"`},
		{"aws_ec2_transit_gateway_route", "aws_ec2_transit_gateway_route", "tgw-rtb-0123456789abcdef0/10.0.0.0/8", `"id":"tgw-rtb-0123456789abcdef0_10.1.0.0/8"`},
	} {
		inv := adoptFile(t, fmt.Sprintf(compositeInventory, "us-east-1", tc.kind, tc.key, ""))
		state := adoptFile(t, fmt.Sprintf(compositeState, tc.stateType, `"attributes":{`+tc.attrs+`}`))
		r := readAdoption(t, "--inventory", inv, "--state", state, "--bind", networkScope)
		if len(r.Findings) != 1 || r.Unsupported == 0 || r.Findings[0].Status != "unsupported" || len(r.Findings[0].Owners) != 0 || r.Findings[0].Block != "" {
			t.Fatalf("inferred match or absence for %s: %+v", tc.kind, r)
		}
	}
}

func TestAdoptS3OwnerSuffixDuplicate(t *testing.T) {
	const kind = "aws_s3_bucket_versioning"
	inv := adoptFile(t, fmt.Sprintf(compositeInventory, "us-east-1", kind, "audit", ""))
	state := func(id string) string {
		return adoptFile(t, fmt.Sprintf(compositeState, kind, `"attributes":{"id":"`+id+`"}`))
	}
	r := readAdoption(t, "--inventory", inv, "--state", state("audit"), "--bind", networkScope, "--state", state("audit,123456789012"), "--bind", "2:aws:123456789012:us-east-1")
	if len(r.Findings) != 1 || r.Findings[0].Status != "duplicate_owners" || len(r.Findings[0].Owners) != 2 {
		t.Fatalf("owner suffix masked duplicate state: %+v", r)
	}
}

func TestAdoptCompositeConflicts(t *testing.T) {
	for _, tc := range []struct{ kind, instance string }{
		{"aws_eks_pod_identity_association", `"attributes":{"id":"a-123","cluster_name":"blue","association_id":"a-123"},"identity":{"cluster_name":"green"}`},
		{"aws_eks_pod_identity_association", `"attributes":{"id":"a-123","cluster_name":"blue","association_arn":"arn:aws:eks:us-east-1:123456789012:podidentityassociation/green/a-123"}`},
		{"aws_s3_bucket_versioning", `"attributes":{"id":"audit,210987654321"}`},
		{"aws_s3_bucket_server_side_encryption_configuration", `"attributes":{"id":"audit"},"identity":{"bucket":"other"}`},
		{"aws_kms_alias", `"attributes":{"id":"alias/app","arn":"arn:aws:kms:us-east-1:123456789012:alias/other"}`},
		{"aws_ecs_task_definition", `"attributes":{"id":"worker","family":"worker","revision":2,"arn":"arn:aws:ecs:us-east-1:123456789012:task-definition/worker:3"}`},
		{"aws_ec2_transit_gateway_route", `"attributes":{"id":"tgw-rtb-0123456789abcdef0_10.0.0.0/8"},"identity":{"destination_cidr_block":"10.0.0.0/24"}`},
	} {
		inv := adoptFile(t, fmt.Sprintf(compositeInventory, "us-east-1", "aws_vpc", "vpc-12345678", ""))
		state := adoptFile(t, fmt.Sprintf(compositeState, tc.kind, tc.instance))
		if out, err := runAdopt(t, "--inventory", inv, "--state", state, "--bind", networkScope); err == nil || out != "" || strings.Contains(err.Error(), "210987654321") {
			t.Fatalf("%s accepted conflicting identity or leaked state", tc.kind)
		}
	}
}

func TestAdoptPodScopeAndAlias(t *testing.T) {
	const kind = "aws_eks_pod_identity_association"
	const meta = `,"config":{"cluster_name":"blue"},"evidence":["caller-account"]`
	inv := fmt.Sprintf(compositeInventory, "us-east-1", kind, "blue,a-123", meta)
	state := fmt.Sprintf(compositeState, kind, `"attributes":{"id":"a-123","association_id":"a-123","cluster_name":"green"}`)
	args := []string{"--inventory", adoptFile(t, inv), "--state", adoptFile(t, state)}
	if out, err := runAdopt(t, args...); err == nil || out != "" {
		t.Fatal("unbound alias established a match")
	}
	r := readAdoption(t, append(args, "--bind", networkScope)...)
	if len(r.Findings) != 2 || r.Findings[0].Status != "unmanaged" || r.Findings[1].Status != "absent" {
		t.Fatalf("matched association across clusters: %+v", r)
	}
	for _, tc := range []struct{ snapshot, raw, key string }{
		{inv, strings.Replace(state, `,"cluster_name":"green"`, "", 1), kind + ".new=blue,a-123"},
		{strings.Replace(inv, meta, meta+`,"links":[{"relation":"managed-by","type":"aws_eks_addon","id":"blue:agent"}]`, 1), state, kind + ".new=blue,a-123"},
		{fmt.Sprintf(compositeInventory, "us-east-1", "aws_kms_alias", "alias/aws/s3", `,"evidence":["caller-account"],"config":{"target_key_id":"12345678-1234-1234-1234-123456789abc"}`), fmt.Sprintf(compositeState, "aws_kms_alias", `"attributes":{"id":"alias/aws/s3"}`), "aws_kms_alias.new=alias/aws/s3"},
	} {
		r := readAdoption(t, "--inventory", adoptFile(t, tc.snapshot), "--state", adoptFile(t, tc.raw), "--bind", networkScope, "--target", "1:"+tc.key)
		if len(r.Findings) == 0 || r.Findings[0].Block != "" || r.Findings[0].Withheld == "" {
			t.Fatalf("unsafe suggestion: %+v", r)
		}
	}
}

func TestAdoptBoundProposals(t *testing.T) {
	for _, tc := range []struct {
		kind, key, config, attrs string
		moveOnly                 bool
	}{
		{"aws_eks_pod_identity_association", "blue,a-123", `"cluster_name":"blue"`, `"id":"a-123","cluster_name":"blue","association_id":"a-123"`, false},
		{"aws_kms_alias", "alias/team/app", `"target_key_id":"12345678-1234-1234-1234-123456789abc"`, `"id":"alias/team/app","name":"alias/team/app"`, true},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			meta := `,"config":{` + tc.config + `},"evidence":["caller-account"]`
			inv := fmt.Sprintf(compositeInventory, "us-east-1", tc.kind, tc.key, meta)
			owned := fmt.Sprintf(compositeState, tc.kind, `"attributes":{`+tc.attrs+`}`)
			const empty = `{"version":4,"resources":[]}`
			imported := `id = "` + tc.key + `"`
			if tc.moveOnly {
				imported = ""
			}
			for _, tt := range []struct {
				inventory, state, want string
				incomplete             bool
			}{
				{inv, empty, imported, false},
				{inv, owned, "from = " + tc.kind + ".old", false},
				{strings.Replace(inv, meta, "", 1), empty, "", false},
				{strings.Replace(inv, `"caller-account"`, `"caller-account","controller-managed"`, 1), owned, "", false},
				{strings.Replace(inv, `"complete"`, `"incomplete"`, 1), empty, "", true},
			} {
				r := readAdoption(t, "--inventory", adoptFile(t, tt.inventory), "--state", adoptFile(t, tt.state), "--bind", networkScope, "--target", "1:"+tc.kind+".new="+tc.key)
				items := r.Findings
				if tt.incomplete {
					if len(items) != 2 || items[0].Item != 0 || items[0].Status != "incomplete" || items[0].Block != "" {
						t.Fatalf("missing incomplete collection finding: %+v", r)
					}
					items = items[1:]
				}
				if len(items) != 1 || items[0].Item != 1 || items[0].TargetState != 1 {
					t.Fatalf("missing targeted inventory item: %+v", r)
				}
				f := items[0]
				if tt.want == "" && (f.Block != "" || f.Withheld == "") || tt.want != "" && !strings.Contains(f.Block, tt.want) {
					t.Fatalf("expected %q: %+v", tt.want, r)
				}
			}
		})
	}
}
