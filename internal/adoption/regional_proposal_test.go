// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

type edit = func(*inventory.Resource)

// vettedCase is an object that qualifies for a proposal, with changes that
// each remove one part of the proof.
type vettedCase struct {
	kind, arn string // The ARN that state records, if any.
	resource  inventory.Resource
	parent    string // The parent that must be account-owned in the same scan.
	unowned   bool   // The response names no owner.
	moveOnly  bool
	importID  string // The import ID, if it is not the inventory key.
	edits     []edit
}

// fresh returns the object as discovery records it before it inspects tags.
func (tc vettedCase) fresh() inventory.Resource {
	r := tc.resource
	r.Ownership, r.Evidence = "account", []string{"caller-account"}
	if tc.unowned {
		r.Ownership, r.Evidence = "unknown", []string{inventory.OwnerUnverified}
	}
	return r
}

func (tc vettedCase) parents() inventory.Collection {
	id := "vpc-0123456789abcdef0"
	if tc.parent == "aws_ec2_transit_gateway" {
		id = "tgw-0123456789abcdef0"
	}
	kind := tc.parent
	if kind == "" {
		kind = "aws_subnet" // A type that proves nothing here.
		return inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{}}
	}
	return inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: id, Ownership: "account", Evidence: []string{"caller-account"}}}}
}

func vettedCases() []vettedCase {
	const (
		scoped = ":us-east-1:123456789012:"
		ec2    = "arn:aws:ec2" + scoped
		secret = "arn:aws:secretsmanager" + scoped + "secret:team/db-AbC123"
		hex    = "0123456789abcdef0"
		uid    = "11111111-2222-3333-4444-555555555555"
		wall   = "arn:aws:network-firewall" + scoped + "firewall/edge"
		policy = "arn:aws:network-firewall" + scoped + "firewall-policy/edge"
		lb     = "arn:aws:elasticloadbalancing" + scoped + "loadbalancer/app/web/0123456789abcdef"

		machine  = "arn:aws:states" + scoped + "stateMachine:orders"
		rules    = "arn:aws:network-firewall" + scoped + "stateful-rulegroup/edge"
		resolver = "arn:aws:route53resolver" + scoped
	)
	link := func(kind, id, owner string, change func(*inventory.Link)) []inventory.Link {
		l := inventory.Link{Relation: "parent", Type: kind, ID: id, Account: owner, Inferred: owner == ""}
		if change != nil {
			change(&l)
		}
		return []inventory.Link{l}
	}
	// Edits that break the link to the parent whose owner is the proof.
	unlinked := func(kind, id, owner string) []edit {
		var edits []edit
		for _, change := range []func(*inventory.Link){
			func(l *inventory.Link) { l.Account = "210987654321" },
			func(l *inventory.Link) { l.Region = "us-west-2" },
			func(l *inventory.Link) { l.ID = strings.Replace(l.ID, "0123", "1111", 1) },
		} {
			edits = append(edits, func(r *inventory.Resource) { r.Links = link(kind, id, owner, change) })
		}
		return append(edits, func(r *inventory.Resource) { r.Links = nil }, func(r *inventory.Resource) {
			second := link(kind, id, owner, func(l *inventory.Link) { l.ID = strings.Replace(l.ID, "0123", "1111", 1) })
			r.Links = append(link(kind, id, owner, nil), second...)
		})
	}
	set := func(field, value string) edit {
		return func(r *inventory.Resource) {
			r.Config = maps.Clone(r.Config)
			r.Config[field] = value
		}
	}
	return []vettedCase{
		{kind: "aws_secretsmanager_secret", arn: secret, resource: inventory.Resource{ID: secret, Name: "team/db"}, edits: []edit{
			func(r *inventory.Resource) { r.Name = "other" },
			func(r *inventory.Resource) { r.Name = "" },
			func(r *inventory.Resource) {
				r.Links = []inventory.Link{{Relation: "primary_secret", Type: "aws_secretsmanager_secret", ID: secret, Region: "us-west-2"}}
			},
		}},
		{kind: "aws_efs_file_system", arn: "arn:aws:elasticfilesystem" + scoped + "file-system/fs-" + hex, resource: inventory.Resource{ID: "fs-" + hex}},
		{kind: "aws_efs_access_point", arn: "arn:aws:elasticfilesystem" + scoped + "access-point/fsap-" + hex, resource: inventory.Resource{ID: "fsap-" + hex}},
		{kind: "aws_internet_gateway", arn: ec2 + "internet-gateway/igw-" + hex, parent: "aws_vpc",
			resource: inventory.Resource{ID: "igw-" + hex, Links: link("aws_vpc", "vpc-"+hex, testAccount, nil)},
			edits: append(unlinked("aws_vpc", "vpc-"+hex, testAccount), func(r *inventory.Resource) {
				r.Links = link("aws_vpc", "vpc-"+hex, "", nil)
			})},
		{kind: "aws_nat_gateway", parent: "aws_vpc", unowned: true,
			resource: inventory.Resource{ID: "nat-" + hex, Config: map[string]string{"state": "available", "availability_mode": "zonal"}, Links: link("aws_vpc", "vpc-"+hex, "", nil)},
			edits:    append(unlinked("aws_vpc", "vpc-"+hex, ""), set("state", "deleted"), set("state", "failed"), set("availability_mode", "regional"))},
		{kind: "aws_egress_only_internet_gateway", parent: "aws_vpc", unowned: true,
			resource: inventory.Resource{ID: "eigw-" + hex, Links: link("aws_vpc", "vpc-"+hex, "", nil)},
			edits:    unlinked("aws_vpc", "vpc-"+hex, "")},
		{kind: "aws_ec2_transit_gateway_route_table", arn: ec2 + "transit-gateway-route-table/tgw-rtb-" + hex, parent: "aws_ec2_transit_gateway", unowned: true,
			resource: inventory.Resource{ID: "tgw-rtb-" + hex, Links: link("aws_ec2_transit_gateway", "tgw-"+hex, "", nil),
				Config: map[string]string{"state": "available", "default_association": "false", "default_propagation": "false"}},
			edits: append(unlinked("aws_ec2_transit_gateway", "tgw-"+hex, ""), set("state", "deleting"), set("default_association", "true"), set("default_propagation", "true"),
				func(r *inventory.Resource) { r.Config = map[string]string{"state": "available"} })},
		{kind: "aws_vpc_endpoint", arn: ec2 + "vpc-endpoint/vpce-" + hex, resource: inventory.Resource{ID: "vpce-" + hex, Config: map[string]string{"service": "com.amazonaws.s3"}},
			edits: []edit{set("service", "com.amazonaws.guardduty-data"), set("service", inventory.NotSet), func(r *inventory.Resource) { r.Config = nil }}},
		{kind: "aws_network_acl", arn: ec2 + "network-acl/acl-" + hex, resource: inventory.Resource{ID: "acl-" + hex}},
		{kind: "aws_route_table", arn: ec2 + "route-table/rtb-" + hex, resource: inventory.Resource{ID: "rtb-" + hex}},
		{kind: "aws_vpc_dhcp_options", arn: ec2 + "dhcp-options/dopt-" + hex, resource: inventory.Resource{ID: "dopt-" + hex}},
		{kind: "aws_vpc_peering_connection", resource: inventory.Resource{ID: "pcx-" + hex}},
		{kind: "aws_ec2_managed_prefix_list", arn: ec2 + "prefix-list/pl-" + hex, resource: inventory.Resource{ID: "pl-" + hex}},
		{kind: "aws_ec2_transit_gateway", arn: ec2 + "transit-gateway/tgw-" + hex, resource: inventory.Resource{ID: "tgw-" + hex}},
		{kind: "aws_ec2_transit_gateway_vpc_attachment", arn: ec2 + "transit-gateway-attachment/tgw-attach-" + hex, resource: inventory.Resource{ID: "tgw-attach-" + hex}},
		{kind: "aws_ec2_transit_gateway_peering_attachment", arn: ec2 + "transit-gateway-attachment/tgw-attach-" + hex, resource: inventory.Resource{ID: "tgw-attach-" + hex}},
		{kind: "aws_vpc_endpoint_service", arn: ec2 + "vpc-endpoint-service/vpce-svc-" + hex, resource: inventory.Resource{ID: "vpce-svc-" + hex}},
		{kind: "aws_flow_log", arn: ec2 + "vpc-flow-log/fl-" + hex, parent: "aws_vpc", unowned: true,
			resource: inventory.Resource{ID: "fl-" + hex, Config: map[string]string{"status": "ACTIVE"}, Links: link("aws_vpc", "vpc-"+hex, "", nil)},
			edits:    append(unlinked("aws_vpc", "vpc-"+hex, ""), set("status", "FAILED"))},
		{kind: "aws_networkfirewall_firewall", arn: wall, resource: inventory.Resource{ID: wall}},
		{kind: "aws_networkfirewall_firewall_policy", arn: policy, resource: inventory.Resource{ID: policy}},
		{kind: "aws_lb", arn: lb, resource: inventory.Resource{ID: lb}},
		{kind: "aws_autoscaling_group", arn: "arn:aws:autoscaling" + scoped + "autoScalingGroup:" + uid + ":autoScalingGroupName/web blue", moveOnly: true, resource: inventory.Resource{ID: "web blue"}},
		{kind: "aws_rds_cluster_instance", arn: "arn:aws:rds" + scoped + "db:app-1", resource: inventory.Resource{ID: "app-1"}},
		{kind: "aws_s3_bucket", arn: "arn:aws:s3:::app-logs", resource: inventory.Resource{ID: "app-logs"}},
		{kind: "aws_api_gateway_rest_api", arn: "arn:aws:apigateway:us-east-1::/restapis/abcdef1234", resource: inventory.Resource{ID: "abcdef1234"}},
		{kind: "aws_apigatewayv2_api", arn: "arn:aws:apigateway:us-east-1::/apis/abcdef1234", resource: inventory.Resource{ID: "abcdef1234"}},
		{kind: "aws_ecs_cluster", arn: "arn:aws:ecs" + scoped + "cluster/prod", importID: "prod", resource: inventory.Resource{ID: "arn:aws:ecs" + scoped + "cluster/prod", Name: "prod"}, edits: []edit{
			func(r *inventory.Resource) { r.Name = "AWSBatch-jobs-0123" },
			func(r *inventory.Resource) { r.Name = "jobs_Batch_0123" },
		}},
		{kind: "aws_ecs_capacity_provider", arn: "arn:aws:ecs" + scoped + "capacity-provider/workers", resource: inventory.Resource{ID: "arn:aws:ecs" + scoped + "capacity-provider/workers"}},
		{kind: "aws_backup_vault", arn: "arn:aws:backup" + scoped + "backup-vault:archive", resource: inventory.Resource{ID: "archive"}},
		{kind: "aws_backup_plan", arn: "arn:aws:backup" + scoped + "backup-plan:" + uid, resource: inventory.Resource{ID: uid}},
		{kind: "aws_db_parameter_group", arn: "arn:aws:rds" + scoped + "pg:app", resource: inventory.Resource{ID: "app"}},
		{kind: "aws_rds_cluster_parameter_group", arn: "arn:aws:rds" + scoped + "cluster-pg:app", resource: inventory.Resource{ID: "app"}},
		{kind: "aws_cloudwatch_event_bus", arn: "arn:aws:events" + scoped + "event-bus/orders", resource: inventory.Resource{ID: "orders"}},
		{kind: "aws_cloudwatch_event_rule", arn: "arn:aws:events" + scoped + "rule/orders/nightly", resource: inventory.Resource{ID: "orders/nightly"}},
		{kind: "aws_scheduler_schedule_group", arn: "arn:aws:scheduler" + scoped + "schedule-group/reports", resource: inventory.Resource{ID: "reports"}},
		{kind: "aws_eks_cluster", arn: "arn:aws:eks" + scoped + "cluster/prod", moveOnly: true, resource: inventory.Resource{ID: "prod"}},
		{kind: "aws_eks_node_group", arn: "arn:aws:eks" + scoped + "nodegroup/prod/web/" + uid, resource: inventory.Resource{ID: "prod:web"}},
		{kind: "aws_eks_fargate_profile", arn: "arn:aws:eks" + scoped + "fargateprofile/prod/web/" + uid, moveOnly: true, resource: inventory.Resource{ID: "prod:web"}},
		{kind: "aws_eks_addon", arn: "arn:aws:eks" + scoped + "addon/prod/vpc-cni/" + uid, moveOnly: true, resource: inventory.Resource{ID: "prod:vpc-cni"}},
		{kind: "aws_eks_identity_provider_config", arn: "arn:aws:eks" + scoped + "identityproviderconfig/prod/oidc/staff/" + uid, moveOnly: true, resource: inventory.Resource{ID: "prod:staff"}},
		{kind: "aws_lambda_event_source_mapping", arn: "arn:aws:lambda" + scoped + "event-source-mapping:" + uid, resource: inventory.Resource{ID: uid}},
		{kind: "aws_docdb_cluster", arn: "arn:aws:rds" + scoped + "cluster:orders", moveOnly: true, resource: inventory.Resource{ID: "orders"}},
		{kind: "aws_docdb_cluster_instance", arn: "arn:aws:rds" + scoped + "db:orders-1", moveOnly: true, resource: inventory.Resource{ID: "orders-1"}},
		{kind: "aws_neptune_cluster", arn: "arn:aws:rds" + scoped + "cluster:graph", moveOnly: true, resource: inventory.Resource{ID: "graph"}},
		{kind: "aws_neptune_cluster_instance", arn: "arn:aws:rds" + scoped + "db:graph-1", moveOnly: true, resource: inventory.Resource{ID: "graph-1"}},
		{kind: "aws_redshift_cluster", arn: "arn:aws:redshift" + scoped + "cluster:warehouse", moveOnly: true, resource: inventory.Resource{ID: "warehouse"}},
		{kind: "aws_db_proxy", arn: "arn:aws:rds" + scoped + "db-proxy:prx-" + hex, resource: inventory.Resource{ID: "edge"}},
		{kind: "aws_db_proxy_endpoint", arn: "arn:aws:rds" + scoped + "db-proxy-endpoint:prx-endpoint-" + hex, resource: inventory.Resource{ID: "edge/read"}},
		{kind: "aws_dms_replication_subnet_group", resource: inventory.Resource{ID: "private"}},
		{kind: "aws_sfn_state_machine", arn: machine, resource: inventory.Resource{ID: machine}},
		{kind: "aws_route53_resolver_firewall_domain_list", arn: resolver + "firewall-domain-list/rslvr-fdl-" + hex, resource: inventory.Resource{ID: "rslvr-fdl-" + hex}},
		{kind: "aws_route53_resolver_firewall_rule_group", arn: resolver + "firewall-rule-group/rslvr-frg-" + hex, resource: inventory.Resource{ID: "rslvr-frg-" + hex}},
		{kind: "aws_route53_resolver_query_log_config", arn: resolver + "resolver-query-log-config/rqlc-" + hex, resource: inventory.Resource{ID: "rqlc-" + hex}},
	}
}

func TestVettedProposalProof(t *testing.T) {
	covered := make(map[string]bool)
	for _, tc := range vettedCases() {
		covered[tc.kind] = true
		t.Run(tc.kind, func(t *testing.T) {
			resource := tc.fresh()
			resource.VetControllers(map[string]string{"team": "data"})
			resource.VetStacks(false)
			parents := tc.parents()
			attributes := `"id":"` + tc.resource.ID + `"`
			if tc.arn != "" {
				attributes += `,"arn":"` + tc.arn + `"`
			}
			owner := tc.kind + ` "attributes":{` + attributes + `}`
			empty, owned := identityState(t, ""), identityState(t, "", owner)
			binding := []string{"1:aws:123456789012:us-east-1"}
			target := []string{"1:" + tc.kind + ".new=" + resource.ID}
			review := func(path string, r inventory.Resource, status string, parents inventory.Collection, targets []string) Finding {
				t.Helper()
				c := inventory.Collection{Type: tc.kind, Status: status, Resources: []inventory.Resource{r}}
				out, err := CompareSnapshot(identitySnapshot(t, "us-east-1", c, parents), []string{path}, binding, targets, "")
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
			withheld := func(name string, r inventory.Resource, status string, parents inventory.Collection) {
				t.Helper()
				for _, path := range []string{empty, owned} {
					if f := review(path, r, status, parents, target); f.Block != "" || f.Withheld == "" {
						t.Fatalf("%s: unsafe proposal: %+v", name, f)
					}
				}
			}

			if f := review(empty, resource, inventory.Complete, parents, nil); f.Block != "" || f.Status != "unmanaged" || f.Ownership != "account" {
				t.Fatalf("proposed without a target: %+v", f)
			}
			id := resource.ID
			if tc.importID != "" {
				id = tc.importID
			}
			want := wantImport(tc.kind, id)
			if tc.moveOnly {
				want = ""
			}
			if f := review(empty, resource, inventory.Complete, parents, target); f.Block != want || tc.moveOnly && f.Withheld != "unproven_import_id" || (f.Note != "") != (untaggedType(tc.kind) && !tc.moveOnly) {
				t.Fatalf("wrong import: %+v", f)
			}
			if f := review(owned, resource, inventory.Complete, parents, target); f.Block != fmt.Sprintf("moved {\n  from = %[1]s.old0\n  to   = %[1]s.new\n}", tc.kind) {
				t.Fatalf("wrong move: %+v", f)
			}

			edits := slices.Concat(tc.edits, []edit{
				func(r *inventory.Resource) { r.Evidence = nil },
				func(r *inventory.Resource) { *r = tc.fresh() }, // An older snapshot, or no tags in the response.
				func(r *inventory.Resource) { r.Evidence = []string{inventory.TagsInspected, inventory.StacksInspected} },
				func(r *inventory.Resource) { // CloudFormation did not always tag every type.
					*r = tc.fresh()
					r.VetControllers(map[string]string{})
				},
				func(r *inventory.Resource) { // Neither tags nor an unfamiliar manager.
					*r = tc.fresh()
					r.VetStacks(false)
				},
				func(r *inventory.Resource) {
					*r = tc.fresh()
					r.VetControllers(map[string]string{})
					r.VetStacks(true)
				},
				func(r *inventory.Resource) {
					*r = tc.fresh()
					r.VetControllers(map[string]string{"managed-by": "external-secrets"})
				},
				func(r *inventory.Resource) {
					*r = tc.fresh()
					r.VetControllers(map[string]string{"managed-by": "platform-team"})
				},
				func(r *inventory.Resource) {
					*r = tc.fresh()
					r.VetControllers(map[string]string{"aws:cloudformation:stack-name": "app"})
				},
				func(r *inventory.Resource) { r.Evidence = append(slices.Clone(r.Evidence), "controller-managed") },
				func(r *inventory.Resource) { r.Ownership, r.Evidence = "unknown", []string{"not-active"} },
				func(r *inventory.Resource) { r.Ownership = "external" },
			})
			for n, change := range edits {
				r := resource
				change(&r)
				withheld(fmt.Sprint("edit ", n), r, inventory.Complete, parents)
			}
			withheld("partial scan", resource, inventory.Incomplete, parents)
			if tc.parent != "" {
				partial, standard, foreign, absent := parents, parents, parents, parents
				id := parents.Resources[0].ID
				partial.Status = inventory.Incomplete
				standard.Resources = []inventory.Resource{{ID: id, Ownership: "external", Evidence: []string{"provider-managed"}}}
				foreign.Resources = []inventory.Resource{{ID: id, Ownership: "external", OwnerAccount: "210987654321", Evidence: []string{"foreign-account"}}}
				absent.Resources = []inventory.Resource{}
				for _, unproven := range []inventory.Collection{partial, standard, foreign, absent} {
					withheld("unproven parent", resource, inventory.Complete, unproven)
				}
			}

			s := identitySnapshot(t, "us-east-1", inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{resource}}, parents)
			if tc.arn != "" {
				other := strings.Replace(tc.arn, "123456789012:", "123456789012:x", 1)
				if other == tc.arn { // The ARN names no account.
					other += "x"
				}
				sibling := tc.kind + ` "attributes":{"id":"` + resource.ID + `","arn":"` + other + `"}`
				if _, err := CompareSnapshot(s, []string{identityState(t, "", sibling)}, binding, target, ""); err == nil {
					t.Fatal("accepted the ARN of another object")
				}
			}
			if _, err := CompareSnapshot(s, []string{empty}, nil, target, ""); err == nil && !tc.moveOnly {
				t.Fatal("proposed into an unbound state")
			}
			for _, status := range []string{`"status":"tainted",`, `"deposed":"01234567",`} {
				path := identityState(t, "", tc.kind+" "+status+owner[len(tc.kind)+1:])
				if f := review(path, resource, inventory.Complete, parents, target); f.Block != "" || f.Withheld == "" {
					t.Fatalf("moved an unstable instance: %+v", f)
				}
			}
		})
	}
	for _, kind := range inventory.Kinds() {
		if vettedType(kind) != covered[kind] {
			t.Errorf("%s: test the proof that its proposals need", kind)
		}
	}
}

// A type that adopts the objects a VPC starts with owns them in state too,
// even after another object took over the default role.
func TestDefaultNetworkOwners(t *testing.T) {
	for kind, id := range map[string]string{"aws_route_table": "rtb-0123456789abcdef0", "aws_network_acl": "acl-0123456789abcdef0"} {
		c := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: id, Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}}}}
		state := identityState(t, "", "aws_default_"+strings.TrimPrefix(kind, "aws_")+` "attributes":{"id":"`+id+`"}`)
		r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", c), []string{state}, []string{"1:aws:123456789012:us-east-1"}, []string{"1:" + kind + ".new=" + id}, "")
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "managed" || r.Findings[0].Withheld != "different_resource_type" || r.Findings[0].Block != "" {
			t.Fatalf("%s: %+v, %v", kind, r, err)
		}
	}
}

func TestReservedProposalNames(t *testing.T) {
	const secrets = "arn:aws:secretsmanager:us-east-1:123456789012:secret:"
	for _, tc := range []struct{ kind, id, name string }{
		{"aws_secretsmanager_secret", secrets + "rds!db-1234-AbC123", "rds!db-1234"},
		{"aws_secretsmanager_secret", secrets + "team/db-AbC123", "db"},
		{"aws_autoscaling_group", "web${self.id}", "web${self.id}"},
		{"aws_s3_bucket", "elasticbeanstalk-us-east-1-123456789012", ""},
		{"aws_ecs_cluster", "arn:aws:ecs:us-east-1:123456789012:cluster/default", "default"},
		{"aws_backup_plan", "aws/efs/11111111-2222-4333-8444-555555555555", ""},
		{"aws_cloudwatch_event_bus", "aws.partner/example.com/orders", ""},
		{"aws_autoscaling_group", "web%{if true}", "web%{if true}"},
		{"aws_eks_addon", "prod:aws-guardduty-agent", "aws-guardduty-agent"},
		{"aws_dms_replication_subnet_group", "default-vpc-0123456789abcdef0", "default-vpc-0123456789abcdef0"},
	} {
		c := inventory.Collection{Type: tc.kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: tc.id, Name: tc.name, Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}}}}
		s := identitySnapshot(t, "us-east-1", c)
		for _, path := range []string{identityState(t, ""), identityState(t, "", tc.kind+` "attributes":{"id":"`+tc.id+`"}`)} {
			r, err := CompareSnapshot(s, []string{path}, []string{"1:aws:123456789012:us-east-1"}, []string{"1:" + tc.kind + ".new=" + tc.id}, "")
			if err != nil || len(r.Findings) != 1 || r.Findings[0].Withheld != "unverified_ownership_or_coverage" || r.Findings[0].Block != "" {
				t.Fatalf("%s: %+v, %v", tc.id, r, err)
			}
		}
	}
}

// Terraform can already manage a cluster member as a standalone instance.
func TestStandaloneOwnerOfClusterMember(t *testing.T) {
	const kind = "aws_rds_cluster_instance"
	member := inventory.Resource{ID: "orders-reader", Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}}
	c := inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{member}}
	const id, other = "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ", "db-ZYXWVUTSRQPONMLKJIHGFEDCBA"
	standalone := func(name, engine string) string {
		return `aws_db_instance "attributes":{"id":"` + id + `","identifier":"` + name + `","engine":"` + engine + `","arn":"arn:aws:rds:us-east-1:123456789012:db:` + name + `"}`
	}
	observed := func(status, id, name, engine string) *inventory.Collection {
		return &inventory.Collection{Type: "aws_db_instance", Status: status, Resources: []inventory.Resource{{ID: id, Name: name, Ownership: "external", Config: map[string]string{"engine": engine}}}}
	}
	const (
		managed = iota
		uncertain
		unmanaged
	)
	for label, tc := range map[string]struct {
		name, engine string // As in state.
		instances    *inventory.Collection
		want         int
	}{
		"same name":                 {"orders-reader", "aurora-mysql", nil, managed},
		"another engine":            {"billing", "postgres", nil, unmanaged},
		"possibly renamed":          {"orders-reader-1", "aurora-mysql", nil, uncertain},
		"unknown engine":            {"billing", "", nil, uncertain},
		"renamed":                   {"orders-reader-1", "aurora-mysql", observed(inventory.Complete, id, "orders-reader", "aurora-mysql"), managed},
		"renamed, partial scan":     {"orders-reader-1", "aurora-mysql", observed(inventory.Incomplete, id, "orders-reader", "aurora-mysql"), managed},
		"another has the old name":  {"orders-reader", "aurora-mysql", observed(inventory.Complete, other, "orders-reader", "aurora-mysql"), unmanaged},
		"not in a partial scan":     {"orders-reader-1", "aurora-mysql", observed(inventory.Incomplete, other, "orders-reader", "aurora-mysql"), uncertain},
		"renamed during the scan":   {"orders-reader-1", "aurora-mysql", observed(inventory.Complete, id, "orders-reader-2", "aurora-mysql"), uncertain},
		"standalone by observation": {"billing", "", observed(inventory.Complete, id, "billing", "postgres"), unmanaged},
	} {
		collections := []inventory.Collection{c}
		if tc.instances != nil {
			collections = append(collections, *tc.instances)
		}
		r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", collections...), []string{identityState(t, "", standalone(tc.name, tc.engine))}, []string{"1:aws:123456789012:us-east-1"}, []string{"1:" + kind + ".new=orders-reader"}, "")
		n := slices.IndexFunc(r.Findings, func(f Finding) bool { return f.Type == kind })
		if err != nil || n < 0 {
			t.Fatalf("%s: %+v, %v", label, r, err)
		}
		f := r.Findings[n]
		got := managed
		switch {
		case strings.HasPrefix(f.Block, "import {"):
			got = unmanaged
		case f.Block == "" && f.Status == "unsupported":
			got = uncertain
		case f.Block != "" || f.Status != "managed" || f.Withheld != "different_resource_type" && f.Withheld != "ambiguous_state_ownership":
			t.Fatalf("%s: %+v", label, f)
		}
		if got != tc.want {
			t.Errorf("%s: %+v", label, f)
		}
	}
}

// A second state object that could be the same one also forbids a move, for
// which the state of the first proves an owner.
func TestUnresolvedClaimForbidsMove(t *testing.T) {
	const kind = "aws_rds_cluster_instance"
	member := inventory.Resource{ID: "orders-reader", Ownership: "account", Evidence: []string{"caller-account", inventory.TagsInspected, inventory.StacksInspected}}
	s := identitySnapshot(t, "us-east-1", inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{member}})
	owner := kind + ` "attributes":{"id":"orders-reader","identifier":"orders-reader","arn":"arn:aws:rds:us-east-1:123456789012:db:orders-reader"}`
	for engine, moves := range map[string]bool{"aurora-mysql": false, "": false, "postgres": true} {
		standalone := `aws_db_instance "attributes":{"id":"db-ABCDEFGHIJKLMNOPQRSTUVWXYZ","identifier":"orders-reader-1","engine":"` + engine + `","arn":"arn:aws:rds:us-east-1:123456789012:db:orders-reader-1"}`
		r, err := CompareSnapshot(s, []string{identityState(t, "", owner, standalone)}, []string{"1:aws:123456789012:us-east-1"}, []string{"1:" + kind + ".new=orders-reader"}, "")
		n := slices.IndexFunc(r.Findings, func(f Finding) bool { return f.Type == kind })
		if err != nil || n < 0 {
			t.Fatalf("%q: %+v, %v", engine, r, err)
		}
		if f := r.Findings[n]; f.Status != "managed" || f.Unresolved == moves || strings.HasPrefix(f.Block, "moved {") != moves || !moves && (f.Block != "" || f.Withheld != "ambiguous_state_ownership") {
			t.Errorf("%q: %+v", engine, f)
		}
	}
}
