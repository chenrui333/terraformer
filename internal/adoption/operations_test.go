// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func reviewState(t *testing.T, region string, rows inventory.Collection, instances ...string) (Report, error) {
	t.Helper()
	return CompareSnapshot(identitySnapshot(t, region, rows), []string{identityState(t, "", instances...)}, []string{"1:aws:" + testAccount + ":" + region}, nil, "")
}

func TestScalingStateIdentities(t *testing.T) {
	const (
		target   = "aws_appautoscaling_target"
		policy   = "aws_appautoscaling_policy"
		table    = "dynamodb/table/events/dynamodb:table:"
		reads    = `"service_namespace":"dynamodb","resource_id":"table/events","scalable_dimension":"dynamodb:table:ReadCapacityUnits"`
		policyID = "arn:aws:autoscaling:us-east-1:" + testAccount + ":scalingPolicy:0a1b:resource/dynamodb/table/events:policyName/"
	)
	for _, tc := range []struct{ name, kind, observed, instance, want string }{
		{"target", target, table + "ReadCapacityUnits", `"attributes":{"id":"table/events",` + reads + `},"identity":{"service_namespace":"dynamodb"}`, "managed"},
		{"seeded target", target, table + "ReadCapacityUnits", `"attributes":{"id":"` + table + `ReadCapacityUnits",` + reads + `}`, "managed"},
		{"other dimension", target, table + "WriteCapacityUnits", `"attributes":{"id":"table/events",` + reads + `}`, "absent"},
		{"resource ID only", target, table + "ReadCapacityUnits", `"attributes":{"id":"table/events"}`, "unsupported"},
		{"contradictory resource", target, table + "ReadCapacityUnits", `"attributes":{"id":"table/orders",` + reads + `}`, "error"},
		{"contradictory identity", target, table + "ReadCapacityUnits", `"attributes":{"id":"table/events",` + reads + `},"identity":{"scalable_dimension":"dynamodb:table:WriteCapacityUnits"}`, "error"},

		{"policy", policy, table + "ReadCapacityUnits/team/cpu", `"attributes":{"id":"team/cpu","name":"team/cpu","arn":"` + policyID + `team/cpu",` + reads + `}`, "managed"},
		{"same name on another dimension", policy, table + "WriteCapacityUnits/cpu", `"attributes":{"id":"cpu","name":"cpu",` + reads + `}`, "absent"},
		{"policy without a name", policy, table + "ReadCapacityUnits/cpu", `"attributes":{"id":"cpu",` + reads + `}`, "unsupported"},
		{"another policy ARN", policy, table + "ReadCapacityUnits/cpu", `"attributes":{"id":"cpu","name":"cpu","arn":"` + policyID + `memory",` + reads + `}`, "error"},
		{"another policy ID", policy, table + "ReadCapacityUnits/cpu", `"attributes":{"id":"memory","name":"cpu",` + reads + `}`, "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := reviewState(t, "us-east-1", identityRows(tc.kind, tc.observed), tc.kind+" "+tc.instance)
			if tc.want == "error" {
				if err == nil {
					t.Fatalf("accepted conflicting evidence: %+v", r)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			switch first, last := r.Findings[0], r.Findings[len(r.Findings)-1]; {
			case tc.want == "managed" && (len(r.Findings) != 1 || first.Status != "managed" || r.Unsupported != 0),
				tc.want == "absent" && (len(r.Findings) != 2 || first.Status != "unmanaged" || last.Status != "absent"),
				tc.want == "unsupported" && (r.Unsupported != 1 || first.Status != "unsupported" || len(first.Owners) != 0):
				t.Fatalf("want %s, got %+v", tc.want, r)
			}
		})
	}
}

// State IDs of the remaining types equal inventory IDs, except that a bucket
// setting can carry its expected owner and IAM names ignore case.
func TestAddedStateIdentities(t *testing.T) {
	const role = "arn:aws:iam::" + testAccount + ":role/data/import"
	for _, tc := range []struct{ kind, region, observed, id, attrs string }{
		{"aws_s3_bucket_logging", "us-east-1", "audit", "audit," + testAccount, `,"bucket":"audit","expected_bucket_owner":"` + testAccount + `"`},
		{"aws_s3_bucket_cors_configuration", "us-east-1", "audit", "audit," + testAccount, `,"bucket":"audit"`},
		{"aws_s3_bucket_object_lock_configuration", "us-east-1", "audit", "audit", `,"bucket":"audit"`},
		{"aws_s3_bucket_notification", "us-east-1", "audit", "audit", `,"bucket":"audit"`},
		{"aws_s3_access_point", "us-east-1", testAccount + ":app", testAccount + ":app", `,"account_id":"` + testAccount + `","arn":"arn:aws:s3:us-east-1:` + testAccount + `:accesspoint/app"`},
		{"aws_rds_cluster_role_association", "us-east-1", "orders," + role, "orders," + role, `,"role_arn":"` + role + `"`},
		{"aws_db_instance_role_association", "us-east-1", "app," + role, "app," + role, ``},
		{"aws_db_proxy_endpoint", "us-east-1", "edge/read", "edge/read", ``},
		{"aws_scheduler_schedule", "us-east-1", "jobs/nightly", "jobs/nightly", `,"name":"nightly","group_name":"jobs","arn":"arn:aws:scheduler:us-east-1:` + testAccount + `:schedule/jobs/nightly"`},
		{"aws_backup_plan", "us-east-1", "aws/efs/11111111-2222-4333-8444-555555555555", "aws/efs/11111111-2222-4333-8444-555555555555", ``},
		{"aws_backup_selection", "us-east-1", "11111111-2222-4333-8444-555555555555", "11111111-2222-4333-8444-555555555555", `,"plan_id":"99999999-2222-4333-8444-555555555555"`},
		{"aws_route53_resolver_rule", "us-east-1", "rslvr-rr-0123456789abcdef0", "rslvr-rr-0123456789abcdef0", `,"owner_id":"` + testAccount + `"`},
		{"aws_iam_user", "global", "Deploy", "deploy", `,"arn":"arn:aws:iam::` + testAccount + `:user/deploy"`},
		{"aws_iam_group_policy", "global", "Ops:read", "ops:read", ``},
		{"aws_cloudfront_response_headers_policy", "global", "658327ea-f89d-4fab-a63d-7e88639e58f6", "658327ea-f89d-4fab-a63d-7e88639e58f6", ``},
	} {
		r, err := reviewState(t, tc.region, identityRows(tc.kind, tc.observed), tc.kind+` "attributes":{"id":"`+tc.id+`"`+tc.attrs+`}`)
		if err != nil || r.Unsupported != 0 || len(r.Findings) != 1 || r.Findings[0].Status != "managed" {
			t.Errorf("%s: %+v, %v", tc.kind, r, err)
		}
		if canImport, canMove := ProposalEligibility(tc.kind); canImport || canMove {
			t.Errorf("%s: unreviewed proposal", tc.kind)
		}
	}
}

// Discovery can miss some variants of these types, so an unmatched owner is
// not evidence that the object is gone.
func TestAddedTypesWithoutProvenAbsence(t *testing.T) {
	const function = "arn:aws:lambda:us-east-1:" + testAccount + ":function:web"
	for kind, id := range map[string]string{
		"aws_s3_bucket_notification":              "logs--use1-az1--x-s3",
		"aws_s3_bucket_logging":                   "logs--use1-az1--x-s3",
		"aws_s3_bucket_cors_configuration":        "logs--use1-az1--x-s3",
		"aws_s3_bucket_object_lock_configuration": "logs--use1-az1--x-s3",
		"aws_s3_access_point":                     testAccount + ":logs--use1-az1--xa-s3",
		"aws_lambda_alias":                        function + ":live",
		"aws_lambda_function_url":                 "web",
	} {
		r, err := reviewState(t, "us-east-1", identityRows(kind), kind+` "attributes":{"id":"`+id+`"}`)
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "unsupported" || len(r.Findings[0].Owners) != 1 {
			t.Errorf("%s: %+v, %v", kind, r, err)
		}
	}
}

// EC2 lists every maintain and request fleet. It lists an instant fleet only by
// ID, so a complete scan says nothing about one.
func TestFleetAbsenceDependsOnType(t *testing.T) {
	const kind, id = "aws_ec2_fleet", "fleet-12345678-1234-1234-1234-123456789012"
	for fleet, want := range map[string]string{`"maintain"`: "absent", `"request"`: "absent", `"instant"`: "unsupported", `"future"`: "unsupported", `null`: "unsupported"} {
		instance := kind + ` "attributes":{"id":"` + id + `","type":` + fleet + `}`
		r, err := reviewState(t, "us-east-1", identityRows(kind), instance)
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != want || (r.Unsupported == 0) != (want == "absent") {
			t.Errorf("%s: want %s, got %+v, %v", fleet, want, r, err)
		}
		partial := identityRows(kind)
		partial.Status = inventory.Incomplete
		if r, err := reviewState(t, "us-east-1", partial, instance); err != nil || r.Findings[len(r.Findings)-1].Status == "absent" {
			t.Errorf("%s: inferred absence from an incomplete scan: %+v, %v", fleet, r, err)
		}
	}
}

// The permission ID joins state and inventory even if this version does not
// know the permission's type. An ID on another service proves nothing.
func TestPermissionIDMatches(t *testing.T) {
	const kind, id = "aws_vpc_endpoint_service_allowed_principal", "vpce-svc-perm-0123456789abcdef0"
	instance := kind + ` "attributes":{"id":"` + id + `","vpc_endpoint_service_id":"` + testService + `","principal_arn":"*"}`
	for _, tc := range []struct {
		name, observed, permission string
		managed                    bool
	}{
		{"future type", memberKey(testService, "future/*"), id, true},
		{"future type without an ID", memberKey(testService, "future/*"), "", false},
		{"another permission", memberKey(testService, "future/*"), id + "1", false},
		{"another service", memberKey("vpce-svc-00000000000000000", "future/*"), id, false},
		{"recreated permission", memberKey(testService, "vpc-endpoint/*"), id + "1", true},
	} {
		rows := identityRows(kind, tc.observed)
		rows.Resources[0].Name = tc.permission
		r, err := reviewState(t, "us-east-1", rows, instance)
		if err != nil || (r.Findings[0].Status == "managed") != tc.managed || (r.Unsupported == 0) != tc.managed {
			t.Errorf("%s: %+v, %v", tc.name, r, err)
		}
		// allowed_principals on the service can grant the same principal.
		if r.Findings[0].Ownership != "unknown" {
			t.Errorf("%s: claimed the parent's grant: %+v", tc.name, r.Findings[0])
		}
	}
}

// The older rule resource records the ID of a single rule, which joins it to
// the same object as the newer types.
func TestLegacyGroupRules(t *testing.T) {
	const legacy, ingress, egress, id = "aws_security_group_rule", "aws_vpc_security_group_ingress_rule", "aws_vpc_security_group_egress_rule", "sgr-0123456789abcdef0"
	rule := func(direction, id string) string {
		return legacy + ` "attributes":{"id":"sgrule-1","type":"` + direction + `","security_group_id":"sg-12345678","security_group_rule_id":` + id + `}`
	}
	standalone := ingress + ` "attributes":{"id":"` + id + `","security_group_rule_id":"` + id + `"}`
	for _, tc := range []struct {
		name, kind  string
		instances   []string
		want        string
		unsupported int
	}{
		{"single rule", ingress, []string{rule("ingress", `"`+id+`"`)}, "managed", 0},
		{"both resources", ingress, []string{rule("ingress", `"`+id+`"`), standalone}, "duplicate_owners", 0},
		{"several sources", ingress, []string{rule("ingress", "null")}, "unknown_ownership", 1},
		{"unscanned direction", egress, []string{rule("ingress", `"`+id+`"`)}, "unknown_ownership", 0},
		{"group owner", ingress, []string{`aws_security_group "attributes":{"id":"sg-12345678","ingress":[{"from_port":443}]}`}, "unknown_ownership", 0},
	} {
		rows := identityRows(tc.kind, id)
		rows.Resources[0].Ownership = "unknown"
		r, err := reviewState(t, "us-east-1", rows, tc.instances...)
		if err != nil || r.Findings[0].Status != tc.want || r.Unsupported != tc.unsupported || r.Findings[0].Block != "" {
			t.Errorf("%s: want %s, got %+v, %v", tc.name, tc.want, r, err)
		}
	}
	// Without a scan of either direction the older resource is not comparable.
	r, err := reviewState(t, "us-east-1", identityRows("aws_vpc"), rule("ingress", `"`+id+`"`))
	if err != nil || r.Unsupported != 1 || len(r.Findings) != 0 {
		t.Errorf("%+v, %v", r, err)
	}
}
