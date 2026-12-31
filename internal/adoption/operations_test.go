// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"os"
	"path/filepath"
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
		stream   = "arn:aws:kafka:us-east-1:" + testAccount + ":cluster/demo/0a1b"
		storage  = `"service_namespace":"kafka","resource_id":"` + stream + `","scalable_dimension":"kafka:broker-storage:VolumeSize"`
		streamed = "kafka/" + stream + "/kafka:broker-storage:VolumeSize"
		scalable = ":scalable-target/0a1b"
		policyID = "arn:aws:autoscaling:us-east-1:" + testAccount + ":scalingPolicy:0a1b:resource/dynamodb/table/events:policyName/"
	)
	for _, tc := range []struct{ name, kind, observed, instance, want string }{
		{"target", target, table + "ReadCapacityUnits", `"attributes":{"id":"table/events",` + reads + `},"identity":{"service_namespace":"dynamodb"}`, "managed"},
		{"seeded target", target, table + "ReadCapacityUnits", `"attributes":{"id":"` + table + `ReadCapacityUnits",` + reads + `}`, "managed"},
		{"other dimension", target, table + "WriteCapacityUnits", `"attributes":{"id":"table/events",` + reads + `}`, "absent"},
		{"resource ID only", target, table + "ReadCapacityUnits", `"attributes":{"id":"table/events"}`, "unsupported"},
		{"contradictory resource", target, table + "ReadCapacityUnits", `"attributes":{"id":"table/orders",` + reads + `}`, "error"},
		{"contradictory identity", target, table + "ReadCapacityUnits", `"attributes":{"id":"table/events",` + reads + `},"identity":{"scalable_dimension":"dynamodb:table:WriteCapacityUnits"}`, "error"},

		{"target whose resource ID is an ARN", target, streamed, `"attributes":{"id":"` + stream + `","arn":"arn:aws:application-autoscaling:us-east-1:` + testAccount + scalable + `",` + storage + `}`, "managed"},
		{"target ARN of another region", target, streamed, `"attributes":{"id":"` + stream + `","arn":"arn:aws:application-autoscaling:us-west-2:` + testAccount + scalable + `",` + storage + `}`, "error"},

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
	const function = "arn:aws:lambda:us-east-1:" + testAccount + ":function:web"
	for _, tc := range []struct{ kind, region, observed, id, attrs string }{
		{"aws_s3_bucket_logging", "us-east-1", "audit", "audit," + testAccount, `,"bucket":"audit","expected_bucket_owner":"` + testAccount + `"`},
		{"aws_s3_bucket_cors_configuration", "us-east-1", "audit", "audit," + testAccount, `,"bucket":"audit"`},
		{"aws_s3_bucket_object_lock_configuration", "us-east-1", "audit", "audit", `,"bucket":"audit"`},
		{"aws_s3_bucket_notification", "us-east-1", "audit", "audit", `,"bucket":"audit"`},
		{"aws_s3_bucket_accelerate_configuration", "us-east-1", "audit", "audit," + testAccount, `,"bucket":"audit"`},
		{"aws_s3_bucket_request_payment_configuration", "us-east-1", "audit", "audit", `,"bucket":"audit"`},
		{"aws_s3_bucket_website_configuration", "us-east-1", "audit", "audit," + testAccount, `,"expected_bucket_owner":"` + testAccount + `"`},
		{"aws_s3_bucket_inventory", "us-east-1", "audit:weekly", "audit:weekly", `,"bucket":"audit","name":"weekly"`},
		{"aws_lambda_function_event_invoke_config", "us-east-1", "web", "web", `,"function_name":"web"`},
		{"aws_lambda_function_event_invoke_config", "us-east-1", "web", "web:$LATEST", ``},
		{"aws_lambda_function_event_invoke_config", "us-east-1", "web/live", "web:live", `,"qualifier":"live"`},
		{"aws_lambda_function_event_invoke_config", "us-east-1", "web/live", function + ":live", ``},
		{"aws_lambda_provisioned_concurrency_config", "us-east-1", "web,live", "web,live", ``},
		{"aws_lambda_provisioned_concurrency_config", "us-east-1", "web,live", function + ",live", ``},
		{"aws_route53_resolver_firewall_rule", "us-east-1", "rslvr-frg-0123456789abcdef:rslvr-fdl-0123456789abcdef", "rslvr-frg-0123456789abcdef:rslvr-fdl-0123456789abcdef", ``},
		{"aws_s3_access_point", "us-east-1", testAccount + ":app", testAccount + ":app", `,"account_id":"` + testAccount + `","arn":"arn:aws:s3:us-east-1:` + testAccount + `:accesspoint/app"`},
		{"aws_rds_cluster_role_association", "us-east-1", "orders," + role, "orders," + role, `,"role_arn":"` + role + `"`},
		{"aws_db_instance_role_association", "us-east-1", "app," + role, "app," + role, ``},
		{"aws_db_proxy_endpoint", "us-east-1", "edge/read", "edge/read", ``},
		{"aws_scheduler_schedule", "us-east-1", "jobs/nightly", "jobs/nightly", `,"name":"nightly","group_name":"jobs","arn":"arn:aws:scheduler:us-east-1:` + testAccount + `:schedule/jobs/nightly"`},
		{"aws_backup_plan", "us-east-1", "aws/efs/11111111-2222-4333-8444-555555555555", "aws/efs/11111111-2222-4333-8444-555555555555", ``},
		{"aws_backup_selection", "us-east-1", "11111111-2222-4333-8444-555555555555", "11111111-2222-4333-8444-555555555555", `,"plan_id":"99999999-2222-4333-8444-555555555555"`},
		{"aws_route53_resolver_rule", "us-east-1", "rslvr-rr-0123456789abcdef0", "rslvr-rr-0123456789abcdef0", `,"owner_id":"` + testAccount + `"`},
		{"aws_cloudtrail", "us-east-1", "arn:aws:cloudtrail:us-east-1:" + testAccount + ":trail/audit", "audit", `,"arn":"arn:aws:cloudtrail:us-east-1:` + testAccount + `:trail/audit"`},
		{"aws_kinesis_stream", "us-east-1", "arn:aws:kinesis:us-east-1:" + testAccount + ":stream/orders", "orders", `,"arn":"arn:aws:kinesis:us-east-1:` + testAccount + `:stream/orders"`},
		{"aws_kinesis_stream", "us-east-1", "arn:aws:kinesis:us-east-1:" + testAccount + ":stream/orders", "arn:aws:kinesis:us-east-1:" + testAccount + ":stream/orders", ``},
		{"aws_iam_user", "global", "Deploy", "deploy", `,"arn":"arn:aws:iam::` + testAccount + `:user/deploy"`},
		{"aws_iam_group_policy", "global", "Ops:read", "ops:read", ``},
		{"aws_cloudfront_response_headers_policy", "global", "658327ea-f89d-4fab-a63d-7e88639e58f6", "658327ea-f89d-4fab-a63d-7e88639e58f6", ``},
	} {
		r, err := reviewState(t, tc.region, identityRows(tc.kind, tc.observed), tc.kind+` "attributes":{"id":"`+tc.id+`"`+tc.attrs+`}`)
		if err != nil || r.Unsupported != 0 || len(r.Findings) != 1 || r.Findings[0].Status != "managed" {
			t.Errorf("%s: %+v, %v", tc.kind, r, err)
		}
		// EFS owns this plan; TestReservedProposalNames covers it.
		if canImport, canMove := ProposalEligibility(tc.kind); (canImport || canMove) && tc.kind != "aws_backup_plan" {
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

		"aws_s3_bucket_metric":                      "logs--use1-az1--x-s3:all",
		"aws_s3_bucket_website_configuration":       "logs",
		"aws_lambda_function_event_invoke_config":   "web:live",
		"aws_lambda_provisioned_concurrency_config": "web,live",
	} {
		r, err := reviewState(t, "us-east-1", identityRows(kind), kind+` "attributes":{"id":"`+id+`"}`)
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "unsupported" || len(r.Findings[0].Owners) != 1 {
			t.Errorf("%s: %+v, %v", kind, r, err)
		}
	}
}

// The function of these IDs can be an ARN. One of another account or region
// contradicts the binding of the state, and a partial one proves nothing.
func TestFunctionSettingsOfAnotherScope(t *testing.T) {
	for kind, separator := range map[string]string{"aws_lambda_function_event_invoke_config": ":", "aws_lambda_provisioned_concurrency_config": ","} {
		observed := map[string]string{":": "web/live", ",": "web,live"}[separator]
		for _, function := range []string{"arn:aws:lambda:us-east-1:210987654321:function:web", "arn:aws:lambda:us-west-2:" + testAccount + ":function:web"} {
			if r, err := reviewState(t, "us-east-1", identityRows(kind, observed), kind+` "attributes":{"id":"`+function+separator+`live"}`); err == nil {
				t.Errorf("%s of %s: %+v", kind, function, r)
			}
		}
		r, err := reviewState(t, "us-east-1", identityRows(kind, observed), kind+` "attributes":{"id":"`+testAccount+":function:web"+separator+`live"}`)
		if err != nil || r.Findings[0].Status == "managed" || r.Unsupported == 0 {
			t.Errorf("%s of a partial ARN: %+v, %v", kind, r, err)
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

// The provider can record the ingress rule's ID for an egress resource, so an
// ID that no scan observed says nothing about whether the rule is gone.
func TestLegacyGroupRulesWithoutProof(t *testing.T) {
	const (
		legacy, in, out = "aws_security_group_rule", "aws_vpc_security_group_ingress_rule", "aws_vpc_security_group_egress_rule"
		one, two        = "sgr-0123456789abcdef0", "sgr-0123456789abcdef1"
	)
	rule := func(direction, id string) string {
		return legacy + ` "attributes":{"id":"sgrule-1","type":"` + direction + `","security_group_rule_id":` + id + `}`
	}
	mapping := filepath.Join(t.TempDir(), "mapping.json")
	const provider = `provider[\"registry.terraform.io/hashicorp/aws\"]`
	if err := os.WriteFile(mapping, []byte(`{"version":1,"workspaces":[{"state":1,"workspace":"main","lineage":"fixture","providers":[
{"provider":"`+provider+`","account":"`+testAccount+`","region":"us-east-1"},{"provider":"`+provider+`.away","account":"`+testAccount+`","region":"us-west-2"}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	standalone := in + ` "attributes":{"id":"` + one + `","security_group_rule_id":"` + one + `"}`
	for _, tc := range []struct {
		name, kind, row string
		instances       []string
		status          string // of the row
		unresolved      bool
		claims          int
	}{
		{"ID of the ingress rule", out, two, []string{rule("egress", `"`+one+`"`)}, "unsupported", true, 1},
		{"several sources next to an owner", in, one, []string{standalone, rule("ingress", "null")}, "managed", true, 1},
		{"no direction", in, one, []string{standalone, rule("", "null")}, "managed", true, 1},
		{"other direction", in, one, []string{standalone, rule("egress", "null")}, "managed", false, 0},
		{"observed rule", in, one, []string{rule("ingress", `"`+one+`"`)}, "managed", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := identitySnapshot(t, "us-east-1", identityRows(tc.kind, tc.row))
			state := identityState(t, "", tc.instances...)
			r, err := CompareSnapshot(s, []string{state}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			if f := r.Findings[0]; f.Status != tc.status || f.Unresolved != tc.unresolved || r.UnresolvedClaims(s) != tc.claims {
				t.Errorf("%+v, %d claims", r, r.UnresolvedClaims(s))
			}
			for _, f := range r.Findings {
				if f.Status == "absent" {
					t.Errorf("inferred absence: %+v", f)
				}
			}
			// A review of another region passes the same doubt to this side.
			away := identitySnapshot(t, "us-west-2", identityRows(tc.kind))
			r, err = CompareSnapshot(away, []string{state}, nil, nil, mapping)
			if err != nil {
				t.Fatal(err)
			}
			if _, ambiguous := r.OutsideClaims(&s.Collections[0])(testAccount, "us-east-1", tc.row); ambiguous != tc.unresolved || r.UnresolvedClaims(away, s) != tc.claims {
				t.Errorf("opposite side: ambiguous %t, %d claims", ambiguous, r.UnresolvedClaims(away, s))
			}
		})
	}
}

// Keys outside the reviewed address grammar cannot be printed as an owner. The
// object still counts, and its row is not reported as unowned.
func TestUnprintableInstanceKeys(t *testing.T) {
	const schedule, rule, id = "aws_scheduler_schedule", "aws_vpc_security_group_ingress_rule", "sgr-0123456789abcdef0"
	keyed := schedule + ` "index_key":"a,b","attributes":{"id":"jobs/nightly"}`
	legacy := `aws_security_group_rule "index_key":"10.0.0.0/8,443","attributes":{"id":"sgrule-1","type":"ingress","security_group_rule_id":"` + id + `"}`
	for _, tc := range []struct {
		name     string
		rows     inventory.Collection
		instance string
		marked   []bool
	}{
		{"unscanned type", identityRows("aws_vpc", "vpc-12345678"), keyed, []bool{false}},
		{"scanned type", identityRows(schedule, "jobs/nightly", "jobs/weekly"), keyed, []bool{true, false}},
		{"group rule", identityRows(rule, id, id[:len(id)-1]+"1"), legacy, []bool{true, false}},
	} {
		r, err := reviewState(t, "us-east-1", tc.rows, tc.instance)
		if err != nil || r.Unsupported != 1 || len(r.Findings) != len(tc.marked) {
			t.Errorf("%s: %+v, %v", tc.name, r, err)
			continue
		}
		for i, marked := range tc.marked {
			if f := r.Findings[i]; f.Unresolved != marked || len(f.Owners) != 0 || (f.Status == "unmanaged") == marked {
				t.Errorf("%s: %+v", tc.name, f)
			}
		}
	}

	// A module key can be the unprintable part.
	path := filepath.Join(t.TempDir(), "state.json")
	data := `{"version":4,"lineage":"fixture","resources":[{"module":"module.jobs[\"a,b\"]","mode":"managed","type":"` + schedule + `","name":"x",
"provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"jobs/nightly"}}]}]}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", identityRows(schedule, "jobs/nightly")), []string{path}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
	if err != nil || r.Unsupported != 1 || !r.Findings[0].Unresolved || r.Findings[0].Status != "unsupported" {
		t.Errorf("module key: %+v, %v", r, err)
	}
}

// Types that a review does not scan must not stop it.
func TestScalingTargetOutsideTheScan(t *testing.T) {
	const cluster = "arn:aws:kafka:us-east-1:" + testAccount + ":cluster/demo/0a1b"
	r, err := reviewState(t, "us-east-1", identityRows("aws_vpc", "vpc-12345678"), `aws_appautoscaling_target "attributes":{"id":"`+cluster+`","resource_id":"`+cluster+
		`","arn":"arn:aws:application-autoscaling:us-east-1:`+testAccount+`:scalable-target/0a1b","service_namespace":"kafka","scalable_dimension":"kafka:broker-storage:VolumeSize"}`)
	if err != nil || r.Findings[0].Status != "unmanaged" {
		t.Errorf("%+v, %v", r, err)
	}
}
