// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
)

const workspaceFixtures = "../internal/adoption/testdata/workspaces/"

func TestAdoptMigrationExitStatus(t *testing.T) {
	const fixture = workspaceFixtures
	const mapping = fixture + "workspaces.json"
	const east = fixture + "east.json"
	const west = fixture + "west.json"
	const platform = fixture + "platform.json"
	const app = fixture + "application.json"
	omitted := adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[]}]}`)
	unsupported := adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_route53_record","status":"complete","resources":[]}]}`)
	global := adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"global","collections":[{"type":"aws_route53_record","status":"complete","resources":[]}]}`)
	empty := adoptFile(t, `{"version":4,"resources":[]}`)
	for _, tc := range []struct {
		name      string
		inventory string
		args      []string
		code      int
	}{
		{"duplicates", east, []string{"--state", platform, "--state", app, "--mapping", mapping}, 6},
		{"other scope", west, []string{"--state", platform, "--state", app, "--mapping", mapping}, 0},
		{"omitted supported collection", omitted, []string{"--state", platform, "--state", app, "--mapping", mapping}, 3},
		{"invalid mapping", east, []string{"--state", app, "--mapping", mapping}, 4},
		{"missing mapping file", east, []string{"--state", app, "--mapping", fixture + "missing.json"}, 1},
		{"no matching scope", global, []string{"--state", platform, "--state", app, "--mapping", mapping}, 4},
		{"empty records", global, []string{"--state", empty, "--bind", "1:aws:123456789012:global"}, 0},
		{"unsupported identity", adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"global","collections":[{"type":"aws_route53_record","status":"complete","resources":[{"id":"incomplete","ownership":"account"}]}]}`), []string{"--state", empty, "--bind", "1:aws:123456789012:global"}, 5},
		{"inventory scope mismatch", unsupported, []string{"--state", empty, "--bind", networkScope}, 1},
		{"unbound new type", east, []string{"--state", app}, 6},
		{"unmanaged", east, []string{"--state", empty, "--bind", networkScope}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--inventory", tc.inventory, "--format", "json", "--detailed-exitcode"}, tc.args...)
			out, err := runAdopt(t, args...)
			code, diagnostic := ExitStatus(err)
			if code != tc.code || (out == "") != (diagnostic != nil) {
				t.Fatalf("got %d, %v, %q", code, diagnostic, out)
			}
			if diagnostic != nil {
				return
			}
			var report adoption.Report
			if err := json.Unmarshal([]byte(out), &report); err != nil {
				t.Fatal(err)
			}
			switch tc.name {
			case "other scope":
				if report.OutOfScope != 4 || len(report.Findings) != 1 || report.Findings[0].Status != "managed" || report.Findings[0].Owners[0].Workspace != "platform" {
					t.Fatalf("mixed account owners: %+v", report)
				}
			case "omitted supported collection":
				for _, f := range report.Findings {
					if f.Type == "aws_s3_bucket" && f.Readiness != "insufficient_coverage" {
						t.Fatalf("omitted collection mistaken for unsupported type: %+v", f)
					}
				}
			}
		})
	}
}

func TestAdoptAWSManagedPolicyIsExternal(t *testing.T) {
	const snapshot = `{"version":1,"provider":"aws","account":"123456789012","region":"global","collections":[{"type":"aws_iam_policy","status":"complete","resources":[
		{"id":"arn:aws:iam::aws:policy/service-role/Example","ownership":"external","evidence":["provider-managed"]},
		{"id":"arn:aws:iam::123456789012:policy/team/Example","ownership":"account","evidence":["caller-account"]}
	]}]}`
	state := adoptFile(t, `{"version":4,"resources":[{"mode":"managed","type":"aws_iam_policy","name":"example","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"arn:aws:iam::123456789012:policy/team/Example"}}]}]}`)
	args := []string{"--state", state, "--bind", "1:aws:123456789012:global", "--inventory"}
	r := readAdoption(t, append(args, adoptFile(t, snapshot))...)
	if len(r.Findings) != 2 || r.Findings[0].Status != "managed" || r.Findings[1].Status != "controller_or_external" || r.Findings[1].Account != "aws" || len(r.Findings[1].Owners) != 0 || r.Findings[1].Readiness != "blocked" {
		t.Fatalf("AWS-managed policy misclassified: %+v", r)
	}
	for _, invalid := range []string{
		strings.Replace(snapshot, `"external"`, `"account"`, 1),
		strings.Replace(snapshot, `iam::aws:`, `iam::210987654321:`, 1),
		strings.Replace(snapshot, `arn:aws:iam::aws:`, `arn:aws-cn:iam::aws:`, 1),
	} {
		if out, err := runAdopt(t, append(args, adoptFile(t, invalid))...); err == nil || out != "" {
			t.Fatal("accepted inconsistent IAM policy ownership")
		}
	}
}

func TestAdoptCatalogScopeAndStateIDs(t *testing.T) {
	const arn = "arn:aws:ecs:us-west-2:210987654321:cluster/application"
	inv := adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_ecs_cluster","status":"complete","resources":[{"id":"`+arn+`","ownership":"account"}]}]}`)
	state := adoptFile(t, `{"version":4,"resources":[{"mode":"managed","type":"aws_ecs_cluster","name":"app","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"`+arn+`"}}]}]}`)
	empty := adoptFile(t, `{"version":4,"resources":[]}`)
	for _, paths := range [][2]string{{inv, empty}, {workspaceFixtures + "east.json", state}} {
		if out, err := runAdopt(t, "--inventory", paths[0], "--state", paths[1], "--bind", networkScope); err == nil || out != "" {
			t.Fatal("accepted foreign ARN as a local ID")
		}
	}
	inv = adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_rds_cluster_instance","status":"complete","resources":[{"id":"app-reader","ownership":"account"}]}]}`)
	state = adoptFile(t, `{"version":4,"resources":[{"mode":"managed","type":"aws_rds_cluster_instance","name":"app","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"app-reader","dbi_resource_id":"db-ABCDEFGHIJKLMNOPQRSTUVWXYZ","arn":"arn:aws:rds:us-east-1:123456789012:db:app-reader"}}]}]}`)
	r := readAdoption(t, "--inventory", inv, "--state", state, "--bind", networkScope, "--target", "1:aws_rds_cluster_instance.new=app-reader")
	if len(r.Findings) != 1 || r.Findings[0].Status != "managed" || r.Findings[0].Withheld != "state_matching_only" || r.Findings[0].Block != "" {
		t.Fatalf("lost direct cluster member identity: %+v", r)
	}
}

const migrationMap = `{"version":1,"workspaces":[
 {"state":1,"workspace":"platform","lineage":"SECRET_PLATFORM","providers":[
   {"provider":"provider[\"registry.terraform.io/hashicorp/aws\"].east","account":"123456789012","region":"us-east-1"},
   {"provider":"provider[\"registry.terraform.io/hashicorp/aws\"].west","account":"210987654321","region":"us-west-2"}]},
 {"state":2,"workspace":"application","lineage":"SECRET_APPLICATION","providers":[
   {"provider":"provider[\"registry.opentofu.org/hashicorp/aws\"].env[\"prod\"]","account":"123456789012","region":"us-east-1"}]}
]}`

const platformState = `{"version":4,"lineage":"SECRET_PLATFORM","resources":[
 {"mode":"managed","type":"aws_vpc","name":"shared","provider":"provider[\"registry.terraform.io/hashicorp/aws\"].east","instances":[{"attributes":{"id":"vpc-12345678"}}]},
 {"mode":"managed","type":"aws_vpc","name":"west","provider":"provider[\"registry.terraform.io/hashicorp/aws\"].west","instances":[{"attributes":{"id":"vpc-87654321","arn":"arn:aws:ec2:us-west-2:210987654321:vpc/vpc-87654321"}}]}
]}`

const applicationState = `{"version":4,"lineage":"SECRET_APPLICATION","resources":[
 {"mode":"managed","type":"aws_vpc","name":"shared","instances":[{"provider":"provider[\"registry.opentofu.org/hashicorp/aws\"].env[\"prod\"]","attributes":{"id":"vpc-12345678"}}]}
]}`

func TestAdoptReviewedWorkspaces(t *testing.T) {
	args := []string{"--inventory", adoptFixtures + "inventory.json", "--state", adoptFile(t, platformState), "--state", adoptFile(t, applicationState), "--mapping", adoptFile(t, migrationMap),
		"--target", "1:aws_vpc.destination=vpc-87654321", "--target", "2:aws_vpc.shared_new=vpc-12345678"}
	r := readAdoption(t, args...)
	if r.OutOfScope != 1 || r.Region != "us-east-1" {
		t.Fatalf("lost scope boundary: %+v", r)
	}
	var duplicate, unmanaged bool
	for _, f := range r.Findings {
		if f.Block != "" {
			t.Fatalf("unsafe proposal: %+v", f)
		}
		switch f.Status {
		case "duplicate_owners":
			duplicate = len(f.Owners) == 2 && f.Owners[0].Workspace == "platform" && f.Owners[1].Workspace == "application" && f.Withheld == "ambiguous_state_ownership"
		case "unmanaged":
			if f.Type == "aws_vpc" {
				unmanaged = f.Withheld == "ambiguous_destination_scope" && f.Readiness == "blocked"
			}
		}
	}
	groups := map[string]int{}
	for _, g := range r.Summary {
		if g.Status == "duplicate_owners" && g.Service == "vpc" && g.Type == "aws_vpc" && g.Readiness == "blocked" && g.Ownership == "account" && g.Account == "123456789012" && g.Region == "us-east-1" {
			groups[g.Workspace] += g.Count
		}
	}
	if !duplicate || !unmanaged || groups["application"] != 1 || groups["platform"] != 1 {
		t.Fatalf("missing workspace evidence: %+v", r)
	}
	text, err := runAdopt(t, args...)
	if err != nil || !strings.Contains(text, "workspace=application") || !strings.Contains(text, "readiness=blocked") || strings.Contains(text, "aws_vpc.west") {
		t.Fatalf("unsafe workspace report: %s, %v", text, err)
	}
}

func TestAdoptRejectsUnreviewedMappings(t *testing.T) {
	one, two := adoptFile(t, platformState), adoptFile(t, applicationState)
	for _, tc := range []struct{ name, before, after string }{
		{"duplicate key", `"version":1`, `"version":1,"version":1`},
		{"unknown key", `"version":1`, `"version":1,"SECRET":true`},
		{"wrong lineage", "SECRET_APPLICATION", "SECRET_WRONG"},
		{"duplicate state", `"state":2`, `"state":1`},
		{"duplicate label", `"application"`, `"platform"`},
		{"missing alias", ".west", ".other"},
		{"conflicting alias", ".west", ".east"},
		{"wrong key", `\"prod\"`, `\"test\"`},
		{"wrong region", "us-west-2", "us-west-1"},
		{"wrong account", "210987654321", "123456789012"},
		{"wrong scope", "us-east-1", "eu-west-1"},
		{"both modes", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mapping := strings.ReplaceAll(migrationMap, tc.before, tc.after)
			args := []string{"--inventory", adoptFixtures + "inventory.json", "--state", one, "--state", two, "--mapping", adoptFile(t, mapping)}
			if tc.name == "both modes" {
				args = append(args, "--bind", networkScope)
			}
			if text, err := runAdopt(t, args...); err == nil || text != "" {
				t.Fatalf("accepted unreviewed evidence: %s, %v", text, err)
			}
		})
	}
}

func TestAdoptForeignOwnerIsNotLocal(t *testing.T) {
	inv := adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-12345678","owner_account":"210987654321","ownership":"external"}]}]}`)
	r := readAdoption(t, "--inventory", inv, "--state", adoptFile(t, applicationState), "--bind", networkScope, "--target", "1:aws_vpc.new=vpc-12345678")
	if len(r.Findings) != 2 || len(r.Findings[0].Owners) != 0 || r.Findings[0].Account != "210987654321" || r.Findings[0].Withheld != "foreign_owner" || r.Findings[0].Block != "" || r.Findings[1].Account != "123456789012" || len(r.Findings[1].Owners) != 1 {
		t.Fatalf("merged local and foreign identity: %+v", r)
	}
}
