// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestRegionalProposalProof(t *testing.T) {
	const (
		scoped = ":us-east-1:123456789012:"
		key    = "12345678-1234-1234-1234-123456789abc"
		secret = "arn:aws:secretsmanager" + scoped + "secret:team/db-AbC123"
		vpc    = "vpc-0123456789abcdef0"
	)
	type edit = func(*inventory.Resource)
	field := func(name, value string) edit {
		return func(r *inventory.Resource) {
			r.Config = maps.Clone(r.Config)
			r.Config[name] = value
		}
	}
	rename := func(r *inventory.Resource) { r.Name = "other" }
	unnamed := func(r *inventory.Resource) { r.Name = "" }
	family := map[string]string{"family": "postgres16", "default_group": "false"}
	groupEdits := []edit{rename, unnamed, field("default_group", "true"), field("default_group", ""), field("family", ""), field("family", "docdb5.0"), field("family", "neptune1.3")}
	attached := inventory.Link{Relation: "vpc", Type: "aws_vpc", ID: vpc, Account: testAccount}
	link := func(change func(*inventory.Link)) edit {
		return func(r *inventory.Resource) {
			l := attached
			change(&l)
			r.Links = []inventory.Link{l}
		}
	}
	for _, tc := range []struct {
		kind, arn string
		resource  inventory.Resource
		moveOnly  bool
		edits     []edit
	}{
		{"aws_db_parameter_group", "arn:aws:rds" + scoped + "pg:app", inventory.Resource{ID: "app", Name: "app", Config: family}, false, groupEdits},
		{"aws_rds_cluster_parameter_group", "arn:aws:rds" + scoped + "cluster-pg:app", inventory.Resource{ID: "app", Name: "app", Config: family}, false, groupEdits},
		{"aws_db_subnet_group", "arn:aws:rds" + scoped + "subgrp:app", inventory.Resource{ID: "app", Name: "app"}, true, []edit{rename, unnamed}},
		{"aws_kms_key", "arn:aws:kms" + scoped + "key/" + key, inventory.Resource{ID: key, Config: map[string]string{"key_manager": "CUSTOMER", "origin": "AWS_KMS", "key_state": "Enabled"}}, false,
			[]edit{field("key_manager", "AWS"), field("key_manager", ""), field("origin", "EXTERNAL"), field("origin", ""), field("key_state", "PendingDeletion"), field("key_state", "Unavailable"), field("multi_region_key_type", "REPLICA")}},
		{"aws_secretsmanager_secret", secret, inventory.Resource{ID: secret, Name: "team/db"}, false,
			[]edit{rename, unnamed, func(r *inventory.Resource) {
				r.Links = []inventory.Link{{Relation: "primary_secret", Type: "aws_secretsmanager_secret", ID: secret, Region: "us-west-2"}}
			}}},
		{"aws_internet_gateway", "arn:aws:ec2" + scoped + "internet-gateway/igw-0123456789abcdef0", inventory.Resource{ID: "igw-0123456789abcdef0", Links: []inventory.Link{attached}}, false,
			[]edit{
				func(r *inventory.Resource) { r.Links = nil },
				link(func(l *inventory.Link) { l.Inferred = true }),
				link(func(l *inventory.Link) { l.Account = "210987654321" }),
				link(func(l *inventory.Link) { l.Region = "us-west-2" }),
				link(func(l *inventory.Link) { l.ID = "vpc-11111111111111111" }),
				func(r *inventory.Resource) {
					second := attached
					second.ID = "vpc-11111111111111111"
					r.Links = []inventory.Link{attached, second}
				},
			}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			resource := tc.resource
			resource.Ownership, resource.Evidence = "account", []string{"caller-account"}
			network := inventory.Collection{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: vpc, Ownership: "account", Evidence: []string{"caller-account"}}}}
			owner := tc.kind + ` "attributes":{"id":"` + resource.ID + `","arn":"` + tc.arn + `"}`
			empty, owned := identityState(t, ""), identityState(t, "", owner)
			binding := []string{"1:aws:123456789012:us-east-1"}
			target := []string{"1:" + tc.kind + ".new=" + resource.ID}
			review := func(path string, r inventory.Resource, status string, vpcs inventory.Collection, targets []string) Finding {
				t.Helper()
				c := inventory.Collection{Type: tc.kind, Status: status, Resources: []inventory.Resource{r}}
				out, err := CompareSnapshot(identitySnapshot(t, "us-east-1", c, vpcs), []string{path}, binding, targets, "")
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range out.Findings {
					if f.Type == tc.kind && f.Item == 1 {
						return f
					}
				}
				t.Fatalf("lost observation: %+v", out)
				return Finding{}
			}
			withheld := func(name string, r inventory.Resource, status string, vpcs inventory.Collection) {
				t.Helper()
				for _, path := range []string{empty, owned} {
					if f := review(path, r, status, vpcs, target); f.Block != "" || f.Withheld == "" {
						t.Fatalf("%s: unsafe proposal: %+v", name, f)
					}
				}
			}

			if f := review(empty, resource, inventory.Complete, network, nil); f.Block != "" || f.Status != "unmanaged" {
				t.Fatalf("proposed without a target: %+v", f)
			}
			f := review(empty, resource, inventory.Complete, network, target)
			if want := fmt.Sprintf("import {\n  to = %s.new\n  id = %q\n}", tc.kind, resource.ID); !tc.moveOnly && f.Block != want || tc.moveOnly && (f.Block != "" || f.Withheld != "unproven_import_id") {
				t.Fatalf("wrong import: %+v", f)
			}
			if f := review(owned, resource, inventory.Complete, network, target); f.Block != fmt.Sprintf("moved {\n  from = %[1]s.old0\n  to   = %[1]s.new\n}", tc.kind) {
				t.Fatalf("wrong move: %+v", f)
			}

			edits := slices.Concat(tc.edits, []edit{
				func(r *inventory.Resource) { r.Evidence = nil },
				func(r *inventory.Resource) { r.Evidence = []string{"caller-account", "controller-managed"} },
				func(r *inventory.Resource) { r.Ownership = "unknown" },
				func(r *inventory.Resource) { r.Ownership = "external" },
			})
			for n, change := range edits {
				r := resource
				change(&r)
				withheld(fmt.Sprint("edit ", n), r, inventory.Complete, network)
			}
			withheld("partial scan", resource, inventory.Incomplete, network)
			if tc.kind == "aws_internet_gateway" {
				partial, standard, foreign := network, network, network
				partial.Status = inventory.Incomplete
				standard.Resources = []inventory.Resource{{ID: vpc, Ownership: "external", Evidence: []string{"provider-managed"}}}
				foreign.Resources = []inventory.Resource{{ID: vpc, Ownership: "external", OwnerAccount: "210987654321", Evidence: []string{"foreign-account"}}}
				for _, vpcs := range []inventory.Collection{partial, standard, foreign} {
					withheld("unproven VPC", resource, inventory.Complete, vpcs)
				}
			}

			s := identitySnapshot(t, "us-east-1", inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{resource}}, network)
			sibling := tc.kind + ` "attributes":{"id":"` + resource.ID + `","arn":"` + tc.arn + `x"}`
			if _, err := CompareSnapshot(s, []string{identityState(t, "", sibling)}, binding, target, ""); err == nil {
				t.Fatal("accepted the ARN of another object")
			}
			if _, err := CompareSnapshot(s, []string{empty}, nil, target, ""); err == nil {
				t.Fatal("proposed into an unbound state")
			}
			for _, status := range []string{`"status":"tainted",`, `"deposed":"01234567",`} {
				path := identityState(t, "", tc.kind+" "+status+owner[len(tc.kind)+1:])
				if f := review(path, resource, inventory.Complete, network, target); f.Block != "" || f.Withheld == "" {
					t.Fatalf("moved an unstable instance: %+v", f)
				}
			}
		})
	}
}

func TestReservedProposalNames(t *testing.T) {
	const secrets = "arn:aws:secretsmanager:us-east-1:123456789012:secret:"
	family := map[string]string{"family": "postgres16", "default_group": "false"}
	key := map[string]string{"key_manager": "CUSTOMER", "origin": "AWS_KMS", "key_state": "Enabled"}
	for _, tc := range []struct {
		kind, id, name string
		config         map[string]string
	}{
		{"aws_db_parameter_group", "default.postgres16", "default.postgres16", family},
		{"aws_rds_cluster_parameter_group", "default.aurora-postgresql16", "default.aurora-postgresql16", family},
		{"aws_db_subnet_group", "default-vpc-12345678", "default-vpc-12345678", nil},
		{"aws_db_subnet_group", "rds-ec2-db-subnet-group-1", "rds-ec2-db-subnet-group-1", nil},
		{"aws_secretsmanager_secret", secrets + "rds!db-1234-AbC123", "rds!db-1234", nil},
		{"aws_kms_key", "mrk-00000000000000000000000000000000", "", key},
	} {
		c := inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: tc.id, Name: tc.name, Config: tc.config, Ownership: "account", Evidence: []string{"caller-account"}}}}
		s := identitySnapshot(t, "us-east-1", c)
		for _, path := range []string{identityState(t, ""), identityState(t, "", tc.kind+` "attributes":{"id":"`+tc.id+`"}`)} {
			r, err := CompareSnapshot(s, []string{path}, []string{"1:aws:123456789012:us-east-1"}, []string{"1:" + tc.kind + ".new=" + tc.id}, "")
			if err != nil || len(r.Findings) != 1 || r.Findings[0].Withheld != "unverified_ownership_or_coverage" || r.Findings[0].Block != "" {
				t.Fatalf("%s: %+v, %v", tc.id, r, err)
			}
		}
	}
}

func TestWithheldProposalTypes(t *testing.T) {
	for _, kind := range []string{
		"aws_ecr_repository", "aws_dynamodb_table", "aws_sqs_queue", "aws_nat_gateway", "aws_vpc_endpoint", "aws_launch_template",
		"aws_efs_file_system", "aws_iam_instance_profile", "aws_s3_bucket", "aws_cloudwatch_log_group", "aws_eip", "aws_rds_cluster_instance",
		"aws_cloudwatch_event_rule", "aws_autoscaling_policy", "aws_lb_target_group_attachment", "aws_vpc_endpoint_service_allowed_principal",
	} {
		if spec, ok := inventory.Lookup(kind); !ok || spec.StateID == nil {
			t.Fatalf("%s cannot match state", kind)
		}
		if canImport, canMove := ProposalEligibility(kind); canImport || canMove {
			t.Errorf("%s has an unresolved ownership check", kind)
		}
	}
}
