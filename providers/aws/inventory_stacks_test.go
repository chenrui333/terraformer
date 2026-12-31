// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// CloudFormation left its tags out of older endpoints, so only the stack shows
// who manages this one.
func TestInventoryStacks(t *testing.T) {
	const kind = "AWS::EC2::VPCEndpoint"
	const endpoint = `<DescribeVpcEndpointsResponse><vpcEndpointSet><item><vpcEndpointId>vpce-12345678</vpcEndpointId><state>available</state><requesterManaged>false</requesterManaged><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId><tagSet/></item></vpcEndpointSet></DescribeVpcEndpointsResponse>`
	token := func(action string) map[string]string {
		answers := stackAnswers(stackMember(kind, "other", "CREATE_COMPLETE"))
		answers[action] = strings.Replace(answers[action], "</"+action+"Result>", "<NextToken>same</NextToken></"+action+"Result>", 1)
		return answers
	}
	bare := func(action, list string) map[string]string {
		answers := stackAnswers("")
		answers[action] = "<" + action + "Response><" + action + "Result></" + action + "Result></" + action + "Response>" + list
		return answers
	}
	for name, tc := range map[string]struct {
		answers map[string]string
		status  string
		member  bool
	}{
		"no stack has it":    {unrelatedStack, inventory.Complete, false},
		"member":             {stackAnswers(stackMember(kind, "vpce-12345678", "CREATE_COMPLETE")), inventory.Complete, true},
		"failed deletion":    {stackAnswers(stackMember(kind, "vpce-12345678", "DELETE_FAILED")), inventory.Complete, true},
		"moved to a stack":   {stackAnswers(stackMember(kind, "vpce-12345678", "EXPORT_COMPLETE")), inventory.Complete, true},
		"retained":           {stackAnswers(stackMember(kind, "vpce-12345678", "DELETE_SKIPPED")), inventory.Complete, false},
		"never created":      {stackAnswers(stackMember(kind, "", "CREATE_FAILED")), inventory.Complete, false},
		"no stack list":      {bare("ListStacks", ""), inventory.Incomplete, false},
		"no resource list":   {bare("ListStackResources", ""), inventory.Incomplete, false},
		"no resource type":   {stackAnswers(stackMember("", "other", "CREATE_COMPLETE")), inventory.Incomplete, false},
		"no resource status": {stackAnswers(stackMember(kind, "other", "")), inventory.Incomplete, false},
		"repeated stacks":    {token("ListStacks"), inventory.Incomplete, false},
		"repeated resources": {token("ListStackResources"), inventory.Incomplete, false},
		"denied":             {map[string]string{}, inventory.Incomplete, false},
	} {
		c := computeFixtureWithEnrichment(t, "aws_vpc_endpoint", inventoryManagers(), func(r *http.Request) (*http.Response, error) {
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("Action") == "DescribeVpcEndpoints" {
				return discoveryXML(200, endpoint)
			}
			if body, ok := tc.answers[r.Form.Get("Action")]; ok {
				return discoveryXML(200, body)
			}
			return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>no</Message></Error></ErrorResponse>`)
		})
		if c.Status != tc.status || len(c.Resources) != 1 {
			t.Fatalf("%s: %+v", name, c)
		}
		inspected := slices.Contains(c.Resources[0].Evidence, inventory.StacksInspected)
		if (c.Resources[0].Ownership == "external") != tc.member || inspected != (tc.status == inventory.Complete && !tc.member) {
			t.Fatalf("%s: %+v", name, c)
		}
	}
}

// Each row has an object as its reader records it, and the physical IDs that
// the "Return values" section of the CloudFormation reference documents, at
// https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-<page>.html.
func TestStackPhysicalNames(t *testing.T) {
	const scoped = ":us-east-1:123456789012:"
	type row struct {
		page, id, name string
		physical       []string
	}
	same := func(page, id string) row { return row{page, id, "", []string{id}} }
	const (
		firewall = "arn:aws:network-firewall" + scoped + "firewall/myFirewallName"
		policy   = "arn:aws:network-firewall" + scoped + "firewall-policy/myFirewallPolicyName"
		secret   = "arn:aws:secretsmanager" + scoped + "secret:my-path/my-secret-name-1a2b3c"
		balancer = "arn:aws:elasticloadbalancing" + scoped + "loadbalancer/app/web/50dc6c495c0c9188"
		plan     = "11111111-2222-4333-8444-555555555555"
	)
	rows := map[string]row{
		"aws_db_instance":                  {"rds-dbinstance", "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ", "orders", []string{"orders", "Orders"}},
		"aws_eks_pod_identity_association": {"eks-podidentityassociation", "prod,a-abcdefghijklmnop1", "app", []string{"a-abcdefghijklmnop1", "arn:aws:eks" + scoped + "podidentityassociation/prod/a-abcdefghijklmnop1"}},
		"aws_security_group":               {"ec2-securitygroup", "sg-0123456789abcdef0", "web", []string{"sg-0123456789abcdef0", "web"}},
		"aws_eks_node_group":               {"eks-nodegroup", "cluster-name:nodegroup_name", "nodegroup_name", []string{"cluster-name/nodegroup_name"}},
		"aws_eks_fargate_profile":          {"eks-fargateprofile", "cluster-name:profile_name", "profile_name", []string{"cluster-name/profile_name", "cluster-name|profile_name"}},
		"aws_ecs_cluster":                  {"ecs-cluster", "arn:aws:ecs" + scoped + "cluster/MyStack-MyECSCluster-NT5EUXTNTXXD", "", []string{"MyStack-MyECSCluster-NT5EUXTNTXXD", "arn:aws:ecs" + scoped + "cluster/MyStack-MyECSCluster-NT5EUXTNTXXD"}},
		"aws_ecs_capacity_provider":        {"ecs-capacityprovider", "arn:aws:ecs" + scoped + "capacity-provider/MyStack-MyCapacityProvider-JrwYBzxovGfr", "", []string{"MyStack-MyCapacityProvider-JrwYBzxovGfr"}},
		"aws_cloudwatch_event_rule":        {"events-rule", "orders/mystack-ScheduledRule-ABCDEFGHIJK", "", []string{"mystack-ScheduledRule-ABCDEFGHIJK", "orders|mystack-ScheduledRule-ABCDEFGHIJK"}},

		"aws_vpc":                             same("ec2-vpc", "vpc-0123456789abcdef0"),
		"aws_subnet":                          same("ec2-subnet", "subnet-0123456789abcdef0"),
		"aws_rds_cluster":                     same("rds-dbcluster", "orders"),
		"aws_rds_cluster_instance":            same("rds-dbinstance", "orders-reader"),
		"aws_kms_alias":                       same("kms-alias", "alias/exampleAlias"),
		"aws_internet_gateway":                same("ec2-internetgateway", "igw-0123456789abcdef0"),
		"aws_secretsmanager_secret":           same("secretsmanager-secret", secret),
		"aws_efs_file_system":                 same("efs-filesystem", "fs-0123456789abcdef2"),
		"aws_efs_access_point":                same("efs-accesspoint", "fsap-11111111111111111"),
		"aws_vpc_endpoint":                    same("ec2-vpcendpoint", "vpce-0123456789abcdef0"),
		"aws_vpc_endpoint_service":            same("ec2-vpcendpointservice", "vpce-svc-0123456789abcdef0"),
		"aws_network_acl":                     same("ec2-networkacl", "acl-0123456789abcdef0"),
		"aws_route_table":                     same("ec2-routetable", "rtb-0123456789abcdef0"),
		"aws_vpc_dhcp_options":                same("ec2-dhcpoptions", "dopt-0123456789abcdef0"),
		"aws_vpc_peering_connection":          same("ec2-vpcpeeringconnection", "pcx-0123456789abcdef0"),
		"aws_nat_gateway":                     same("ec2-natgateway", "nat-0a12bc456789de0f1"),
		"aws_egress_only_internet_gateway":    same("ec2-egressonlyinternetgateway", "eigw-0123456789abcdef0"),
		"aws_flow_log":                        same("ec2-flowlog", "fl-0123456abc123abc1"),
		"aws_ec2_managed_prefix_list":         same("ec2-prefixlist", "pl-0123456789abcdef0"),
		"aws_ec2_transit_gateway":             same("ec2-transitgateway", "tgw-0123456789abcdef0"),
		"aws_ec2_transit_gateway_route_table": same("ec2-transitgatewayroutetable", "tgw-rtb-0123456789abcdef0"),
		// Also ec2-transitgatewayvpcattachment.
		"aws_ec2_transit_gateway_vpc_attachment":     same("ec2-transitgatewayattachment", "tgw-attach-0123456789abcdef0"),
		"aws_ec2_transit_gateway_peering_attachment": same("ec2-transitgatewaypeeringattachment", "tgw-attach-0123456789abcdef0"),
		"aws_networkfirewall_firewall":               same("networkfirewall-firewall", firewall),
		"aws_networkfirewall_firewall_policy":        same("networkfirewall-firewallpolicy", policy),
		"aws_lb":                                     same("elasticloadbalancingv2-loadbalancer", balancer),
		"aws_autoscaling_group":                      same("autoscaling-autoscalinggroup", "mystack-myasgroup-NT5EUXTNTXXD"),
		"aws_eks_cluster":                            same("eks-cluster", "myCluster"),
		"aws_api_gateway_rest_api":                   same("apigateway-restapi", "a1bcdef2gh"),
		"aws_apigatewayv2_api":                       same("apigatewayv2-api", "a1bcdef2gh"),
		"aws_s3_bucket":                              same("s3-bucket", "amzn-s3-demo-bucket"),
		"aws_backup_vault":                           same("backup-backupvault", "archive"),
		"aws_backup_plan":                            same("backup-backupplan", plan),
		"aws_db_parameter_group":                     same("rds-dbparametergroup", "app"),
		"aws_rds_cluster_parameter_group":            same("rds-dbclusterparametergroup", "app"),
		"aws_cloudwatch_event_bus":                   same("events-eventbus", "orders"),
		"aws_scheduler_schedule_group":               same("scheduler-schedulegroup", "reports"),
		"aws_docdb_cluster":                          same("docdb-dbcluster", "mycluster"),
		"aws_docdb_cluster_instance":                 same("docdb-dbinstance", "sample-cluster-instance"),
		"aws_neptune_cluster":                        same("neptune-dbcluster", "graph"),
		"aws_neptune_cluster_instance":               same("neptune-dbinstance", "graph-1"),
		"aws_redshift_cluster":                       same("redshift-cluster", "mycluster"),
		"aws_db_proxy":                               same("rds-dbproxy", "edge"),
		"aws_db_proxy_endpoint":                      {"rds-dbproxyendpoint", "edge/read", "read", []string{"read"}},
		"aws_dms_replication_subnet_group":           same("dms-replicationsubnetgroup", "mystack-myrepsubnetgroup-0a12bc456789de0fg"),
		"aws_sfn_state_machine":                      same("stepfunctions-statemachine", "arn:aws:states"+scoped+"stateMachine:HelloWorld-StateMachine"),
		"aws_eks_addon":                              {"eks-addon", "cluster-name:vpc-cni", "vpc-cni", []string{"cluster-name|vpc-cni", "vpc-cni"}},
		"aws_eks_identity_provider_config":           {"eks-identityproviderconfig", "cluster-name:staff", "staff", []string{"cluster-name/oidc/staff", "staff|cluster-name|oidc"}},
		"aws_lambda_event_source_mapping":            same("lambda-eventsourcemapping", plan),
		"aws_networkfirewall_rule_group":             same("networkfirewall-rulegroup", "arn:aws:network-firewall"+scoped+"stateful-rulegroup/myStatefulRuleGroupName"),
		"aws_route53_resolver_firewall_domain_list":  same("route53resolver-firewalldomainlist", "rslvr-fdl-0123456789abcdef"),
		"aws_route53_resolver_firewall_rule_group":   same("route53resolver-firewallrulegroup", "rslvr-frg-0123456789abcdef"),
		"aws_route53_resolver_query_log_config":      same("route53resolver-resolverqueryloggingconfig", "rqlc-0123456789abcdef"),
	}
	for kind, tc := range rows {
		spec, _ := inventory.Lookup(kind)
		if spec.StateID == nil || !spec.StateID.MatchString(tc.id) {
			t.Errorf("%s: %q is not a key of this type", kind, tc.id)
		}
		vet := func(physical string) inventory.Resource {
			members := stackMembers{ids: map[string]bool{}}
			for _, name := range inventory.PhysicalNames(physical) {
				members.ids[name] = true
			}
			r := inventory.Resource{ID: tc.id, Name: tc.name, Ownership: "account", Evidence: []string{"caller-account"}}
			members.vet(kind, &r)
			return r
		}
		for _, physical := range tc.physical {
			if r := vet(physical); r.Ownership != "external" {
				t.Errorf("%s: missed %q (%s): %+v", kind, physical, tc.page, r)
			}
		}
		if r := vet("another"); r.Ownership != "account" || !slices.Contains(r.Evidence, inventory.StacksInspected) {
			t.Errorf("%s: %+v", kind, r)
		}
	}
	for kind, types := range stackTypes {
		if rows[kind].page == "" {
			t.Errorf("%s: test the physical ID that CloudFormation documents", kind)
		}
		// The page name contains the type: rds-dbinstance is RDS::DBInstance.
		if pages := strings.ToLower(strings.ReplaceAll(types, "::", "-")); !slices.Contains(strings.Split(pages, ","), rows[kind].page) {
			t.Errorf("%s: %s is not the type of %s", kind, types, rows[kind].page)
		}
	}
	for _, kind := range inventory.Kinds() {
		spec, _ := inventory.Lookup(kind)
		if canImport, canMove := adoption.ProposalEligibility(kind); (canImport || canMove) && !spec.Global && stackTypes[kind] == "" {
			t.Errorf("%s: a proposal needs the physical ID that CloudFormation documents", kind)
		}
	}

	// Without a known name, no stack listing proves anything.
	for kind, r := range map[string]inventory.Resource{"aws_db_instance": {ID: "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ"}, "aws_sns_topic": {ID: "arn:aws:sns" + scoped + "orders"}} {
		r.Ownership, r.Evidence = "account", []string{"caller-account"}
		(stackMembers{ids: map[string]bool{"another": true}}).vet(kind, &r)
		if slices.Contains(r.Evidence, inventory.StacksInspected) {
			t.Errorf("%s: %+v", kind, r)
		}
	}
}
