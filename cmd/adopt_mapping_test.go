// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"
)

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
