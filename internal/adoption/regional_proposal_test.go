// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestRegionalProposalProof(t *testing.T) {
	const (
		scoped = ":us-east-1:123456789012:"
		secret = "arn:aws:secretsmanager" + scoped + "secret:team/db-AbC123"
		vpc    = "vpc-0123456789abcdef0"
	)
	type edit = func(*inventory.Resource)
	rename := func(r *inventory.Resource) { r.Name = "other" }
	unnamed := func(r *inventory.Resource) { r.Name = "" }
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
		edits     []edit
	}{
		{"aws_secretsmanager_secret", secret, inventory.Resource{ID: secret, Name: "team/db"},
			[]edit{rename, unnamed, func(r *inventory.Resource) {
				r.Links = []inventory.Link{{Relation: "primary_secret", Type: "aws_secretsmanager_secret", ID: secret, Region: "us-west-2"}}
			}}},
		{"aws_efs_file_system", "arn:aws:elasticfilesystem" + scoped + "file-system/fs-0123456789abcdef0", inventory.Resource{ID: "fs-0123456789abcdef0"}, nil},
		{"aws_internet_gateway", "arn:aws:ec2" + scoped + "internet-gateway/igw-0123456789abcdef0", inventory.Resource{ID: "igw-0123456789abcdef0", Links: []inventory.Link{attached}},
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
			resource.Ownership, resource.Evidence = "account", []string{"caller-account", inventory.TagsInspected}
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
			if want := fmt.Sprintf("import {\n  to = %s.new\n  id = %q\n}", tc.kind, resource.ID); f.Block != want {
				t.Fatalf("wrong import: %+v", f)
			}
			if f := review(owned, resource, inventory.Complete, network, target); f.Block != fmt.Sprintf("moved {\n  from = %[1]s.old0\n  to   = %[1]s.new\n}", tc.kind) {
				t.Fatalf("wrong move: %+v", f)
			}

			edits := slices.Concat(tc.edits, []edit{
				func(r *inventory.Resource) { r.Evidence = nil },
				func(r *inventory.Resource) { r.Evidence = []string{"caller-account"} }, // An older snapshot, or no tags in the response.
				func(r *inventory.Resource) { r.Evidence = []string{inventory.TagsInspected} },
				func(r *inventory.Resource) {
					r.Ownership, r.Evidence = "account", []string{"caller-account"}
					r.VetControllers(map[string]string{"managed-by": "external-secrets"})
				},
				func(r *inventory.Resource) {
					r.Ownership, r.Evidence = "account", []string{"caller-account"}
					r.VetControllers(map[string]string{"aws:cloudformation:stack-name": "app"})
				},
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
	for _, tc := range []struct{ kind, id, name string }{
		{"aws_secretsmanager_secret", secrets + "rds!db-1234-AbC123", "rds!db-1234"},
		{"aws_secretsmanager_secret", secrets + "team/db-AbC123", "db"},
	} {
		c := inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: tc.id, Name: tc.name, Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected}}}}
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
		"aws_vpn_gateway", "aws_customer_gateway", "aws_backup_vault", "aws_msk_configuration", "aws_ecs_capacity_provider", "aws_iam_instance_profile", "aws_s3_bucket", "aws_cloudwatch_log_group", "aws_eip", "aws_rds_cluster_instance",
		"aws_kms_key", "aws_db_parameter_group", "aws_rds_cluster_parameter_group", "aws_db_subnet_group",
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
