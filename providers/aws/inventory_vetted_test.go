// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	cbor "github.com/chenrui333/terraformer/internal/cbortest"
	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	vettedCluster = "arn:aws:eks:us-east-1:123456789012:"
	vettedRole    = "arn:aws:iam::123456789012:role/app"
	vettedWall    = "arn:aws:network-firewall:us-east-1:123456789012:"
)

type vettedReader struct {
	kind string
	// The tags replace %t in a response of any of these paths or actions. A
	// key ends in the name of the operation; an empty key answers the rest.
	responses map[string]string
	// The absent, empty and single tag list. Discovery fails without a list.
	empty, tag string
	strict     bool
	unowned    bool
	cbor       func(operation string, tags cbor.List) cbor.Map
}

func vettedReaders() []vettedReader {
	const (
		ec2Tag   = `<tagSet><item><key>%k</key><value>private-response</value></item></tagSet>`
		queryTag = `<Tags><member><Key>%k</Key><Value>private-response</Value></member></Tags>`
		mapTag   = `,"tags":{"%k":"private-response"}`
		vpc      = `<vpcId>vpc-12345678</vpcId>`
		owner    = `<ownerId>123456789012</ownerId>`
	)
	describe := func(kind, action, set, item string) vettedReader {
		return vettedReader{kind: kind, empty: `<tagSet/>`, tag: ec2Tag,
			responses: map[string]string{"": "<" + action + "Response><" + set + "><item>" + item + "%t</item></" + set + "></" + action + "Response>"}}
	}
	unowned := func(r vettedReader) vettedReader { r.unowned = true; return r }
	query := func(action, body string) string {
		return "<" + action + "Response><" + action + "Result>" + body + "</" + action + "Result></" + action + "Response>"
	}
	balancer := func(kind, id string, responses map[string]string) vettedReader {
		responses["DescribeTags"] = query("DescribeTags", `<TagDescriptions><member><ResourceArn>`+id+`</ResourceArn>%t</member></TagDescriptions>`)
		return vettedReader{kind: kind, empty: `<Tags/>`, tag: queryTag, strict: true, responses: responses}
	}
	eks := func(kind string, responses map[string]string) vettedReader {
		responses["/clusters"] = `{"clusters":["dev"]}`
		return vettedReader{kind: kind, empty: `,"tags":{}`, tag: mapTag, responses: responses}
	}
	document := func(kind, engine string) vettedReader {
		body := query("DescribeDBClusters", `<DBClusters><DBCluster><Engine>`+engine+`</Engine><DBClusterIdentifier>app</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:app</DBClusterArn><Status>available</Status>%t</DBCluster></DBClusters>`)
		if strings.HasSuffix(kind, "_instance") {
			body = query("DescribeDBInstances", `<DBInstances><DBInstance><Engine>`+engine+`</Engine><DBInstanceIdentifier>node</DBInstanceIdentifier><DBClusterIdentifier>app</DBClusterIdentifier><DBInstanceArn>arn:aws:rds:us-east-1:123456789012:db:node</DBInstanceArn><DBInstanceStatus>available</DBInstanceStatus>%t</DBInstance></DBInstances>`)
		}
		return vettedReader{kind: kind, empty: `<TagList/>`, tag: `<TagList><Tag><Key>%k</Key><Value>private-response</Value></Tag></TagList>`, responses: map[string]string{"": body}}
	}
	return []vettedReader{
		describe("aws_route_table", "DescribeRouteTables", "routeTableSet", `<routeTableId>rtb-12345678</routeTableId>`+vpc+owner),
		describe("aws_network_acl", "DescribeNetworkAcls", "networkAclSet", `<networkAclId>acl-12345678</networkAclId><default>false</default>`+vpc+owner),
		describe("aws_vpc_dhcp_options", "DescribeDhcpOptions", "dhcpOptionsSet", `<dhcpOptionsId>dopt-12345678</dhcpOptionsId><dhcpConfigurationSet><item><key>domain-name</key><valueSet><item><value>corp.example</value></item></valueSet></item></dhcpConfigurationSet>`+owner),
		describe("aws_internet_gateway", "DescribeInternetGateways", "internetGatewaySet", `<internetGatewayId>igw-12345678</internetGatewayId>`+owner),
		unowned(describe("aws_egress_only_internet_gateway", "DescribeEgressOnlyInternetGateways", "egressOnlyInternetGatewaySet", `<egressOnlyInternetGatewayId>eigw-12345678</egressOnlyInternetGatewayId>`)),
		unowned(describe("aws_nat_gateway", "DescribeNatGateways", "natGatewaySet", `<natGatewayId>nat-12345678</natGatewayId><state>available</state>`+vpc)),
		describe("aws_ec2_managed_prefix_list", "DescribeManagedPrefixLists", "prefixListSet", `<prefixListId>pl-12345678</prefixListId><state>create-complete</state>`+owner),
		describe("aws_vpc_endpoint", "DescribeVpcEndpoints", "vpcEndpointSet", `<vpcEndpointId>vpce-12345678</vpcEndpointId><state>available</state><requesterManaged>false</requesterManaged>`+vpc+owner),
		describe("aws_vpc_peering_connection", "DescribeVpcPeeringConnections", "vpcPeeringConnectionSet", `<vpcPeeringConnectionId>pcx-12345678</vpcPeeringConnectionId><status><code>active</code></status>
			<requesterVpcInfo><region>us-east-1</region>`+vpc+owner+`</requesterVpcInfo><accepterVpcInfo><region>us-east-1</region>`+vpc+owner+`</accepterVpcInfo>`),
		describe("aws_ec2_transit_gateway", "DescribeTransitGateways", "transitGatewaySet", `<transitGatewayId>tgw-12345678</transitGatewayId><state>available</state>`+owner),
		unowned(describe("aws_ec2_transit_gateway_route_table", "DescribeTransitGatewayRouteTables", "transitGatewayRouteTables", `<transitGatewayRouteTableId>tgw-rtb-0123456789abcdef0</transitGatewayRouteTableId><transitGatewayId>tgw-12345678</transitGatewayId><state>available</state>`)),
		describe("aws_ec2_transit_gateway_vpc_attachment", "DescribeTransitGatewayAttachments", "transitGatewayAttachments", `<transitGatewayAttachmentId>tgw-attach-12345678</transitGatewayAttachmentId><state>available</state><resourceType>vpc</resourceType>
			<resourceId>vpc-12345678</resourceId><resourceOwnerId>123456789012</resourceOwnerId><transitGatewayId>tgw-12345678</transitGatewayId><transitGatewayOwnerId>123456789012</transitGatewayOwnerId>`),
		unowned(describe("aws_flow_log", "DescribeFlowLogs", "flowLogSet", `<flowLogId>fl-12345678</flowLogId><flowLogStatus>ACTIVE</flowLogStatus><resourceId>vpc-12345678</resourceId><logDestinationType>s3</logDestinationType><logDestination>arn:aws:s3:::logs</logDestination>`)),
		describe("aws_vpc_endpoint_service", "DescribeVpcEndpointServiceConfigurations", "serviceConfigurationSet", `<serviceId>vpce-svc-12345678</serviceId><serviceState>Available</serviceState>`),
		describe("aws_ec2_transit_gateway_peering_attachment", "DescribeTransitGatewayPeeringAttachments", "transitGatewayPeeringAttachments", `<transitGatewayAttachmentId>tgw-attach-12345678</transitGatewayAttachmentId><state>available</state>
			<requesterTgwInfo><transitGatewayId>tgw-12345678</transitGatewayId><region>us-east-1</region>`+owner+`</requesterTgwInfo><accepterTgwInfo><transitGatewayId>tgw-87654321</transitGatewayId><region>us-west-2</region>`+owner+`</accepterTgwInfo>`),
		{kind: "aws_rds_cluster_instance", empty: `<TagList/>`, tag: `<TagList><Tag><Key>%k</Key><Value>private-response</Value></Tag></TagList>`, responses: map[string]string{"": query("DescribeDBInstances",
			`<DBInstances><DBInstance><Engine>aurora-mysql</Engine><DBInstanceIdentifier>node</DBInstanceIdentifier><DBClusterIdentifier>app</DBClusterIdentifier><DBInstanceArn>arn:aws:rds:us-east-1:123456789012:db:node</DBInstanceArn><DBInstanceStatus>available</DBInstanceStatus>%t</DBInstance></DBInstances>`)}},
		document("aws_docdb_cluster", "docdb"), document("aws_docdb_cluster_instance", "docdb"),
		document("aws_neptune_cluster", "neptune"), document("aws_neptune_cluster_instance", "neptune"),
		{kind: "aws_redshift_cluster", empty: `<Tags/>`, tag: `<Tags><Tag><Key>%k</Key><Value>private-response</Value></Tag></Tags>`, responses: map[string]string{"": query("DescribeClusters",
			`<Clusters><Cluster><ClusterIdentifier>app</ClusterIdentifier><ClusterNamespaceArn>arn:aws:redshift:us-east-1:123456789012:namespace:uuid</ClusterNamespaceArn><ClusterStatus>available</ClusterStatus>%t</Cluster></Clusters>`)}},
		{kind: "aws_autoscaling_group", empty: `<Tags/>`, tag: queryTag, responses: map[string]string{"": query("DescribeAutoScalingGroups",
			`<AutoScalingGroups><member><AutoScalingGroupName>pool</AutoScalingGroupName><AutoScalingGroupARN>arn:aws:autoscaling:us-east-1:123456789012:autoScalingGroup:uuid:autoScalingGroupName/pool</AutoScalingGroupARN><MinSize>0</MinSize><MaxSize>1</MaxSize><DesiredCapacity>0</DesiredCapacity>%t</member></AutoScalingGroups>`)}},
		balancer("aws_lb", testELB, map[string]string{"DescribeLoadBalancers": query("DescribeLoadBalancers", strings.Replace(testELBLBs, "<VpcId>", "<State><Code>active</Code></State><VpcId>", 1))}),
		eks("aws_eks_cluster", map[string]string{"/clusters/dev": `{"cluster":{"name":"dev","arn":"` + vettedCluster + `cluster/dev","roleArn":"` + vettedRole + `","status":"ACTIVE"%t}}`}),
		eks("aws_eks_node_group", map[string]string{"/clusters/dev/node-groups": `{"nodegroups":["web"]}`,
			"/clusters/dev/node-groups/web": `{"nodegroup":{"clusterName":"dev","nodegroupName":"web","nodegroupArn":"` + vettedCluster + `nodegroup/dev/web/uuid","nodeRole":"` + vettedRole + `","status":"ACTIVE"%t}}`}),
		eks("aws_eks_fargate_profile", map[string]string{"/clusters/dev/fargate-profiles": `{"fargateProfileNames":["web"]}`,
			"/clusters/dev/fargate-profiles/web": `{"fargateProfile":{"clusterName":"dev","fargateProfileName":"web","fargateProfileArn":"` + vettedCluster + `fargateprofile/dev/web/uuid","podExecutionRoleArn":"` + vettedRole + `","status":"ACTIVE"%t}}`}),
		{kind: "aws_api_gateway_rest_api", empty: `,"tags":{}`, tag: mapTag, responses: map[string]string{"": `{"item":[{"id":"abcdef1234","name":"orders","apiStatus":"AVAILABLE"%t}]}`}},
		{kind: "aws_apigatewayv2_api", empty: `,"tags":{}`, tag: mapTag, responses: map[string]string{"": `{"items":[{"apiId":"abcdef1234","name":"orders"%t}]}`}},
		{kind: "aws_efs_access_point", empty: `,"Tags":[]`, tag: `,"Tags":[{"Key":"%k","Value":"private-response"}]`,
			responses: map[string]string{"": `{"AccessPoints":[{"AccessPointId":"fsap-11111111","FileSystemId":"fs-11111111","OwnerId":"123456789012","LifeCycleState":"available"%t}]}`}},
		{kind: nfwFirewall, cbor: func(operation string, tags cbor.List) cbor.Map {
			if operation == "ListFirewalls" {
				return cbor.Map{"Firewalls": cbor.List{cbor.Map{"FirewallArn": cbor.String(vettedWall + "firewall/edge")}}}
			}
			firewall := cbor.Map{"FirewallArn": cbor.String(vettedWall + "firewall/edge"), "FirewallPolicyArn": cbor.String(vettedWall + "firewall-policy/edge"),
				"VpcId": cbor.String("vpc-12345678"), "SubnetMappings": cbor.List{cbor.Map{"SubnetId": cbor.String("subnet-12345678")}}}
			if tags != nil {
				firewall["Tags"] = tags
			}
			return cbor.Map{"Firewall": firewall, "FirewallStatus": cbor.Map{"Status": cbor.String("READY")}}
		}},
		{kind: nfwPolicy, cbor: func(operation string, tags cbor.List) cbor.Map {
			if operation == "ListFirewallPolicies" {
				return cbor.Map{"FirewallPolicies": cbor.List{cbor.Map{"Arn": cbor.String(vettedWall + "firewall-policy/edge")}}}
			}
			policy := cbor.Map{"FirewallPolicyArn": cbor.String(vettedWall + "firewall-policy/edge"), "FirewallPolicyStatus": cbor.String("ACTIVE")}
			if tags != nil {
				policy["Tags"] = tags
			}
			return cbor.Map{"FirewallPolicyResponse": policy, "FirewallPolicy": cbor.Map{}}
		}},
	}
}

func (v vettedReader) respond(t *testing.T, r *http.Request, state string, key string) (*http.Response, error) {
	t.Helper()
	if v.cbor != nil {
		var tags cbor.List
		switch state {
		case "untagged":
			tags = cbor.List{}
		case "tagged":
			tags = cbor.List{cbor.Map{"Key": cbor.String(key), "Value": cbor.String("private-response")}}
		}
		return routingCBOR(v.cbor(r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:], tags))
	}
	tags := map[string]string{"untagged": v.empty, "tagged": strings.Replace(v.tag, "%k", key, 1)}[state]
	name := r.URL.Path
	if err := r.ParseForm(); err == nil && r.Form.Get("Action") != "" {
		name = r.Form.Get("Action")
	}
	body, ok := v.responses[name]
	if !ok {
		body, ok = v.responses[""]
	}
	if !ok {
		t.Fatalf("unexpected request %s", name)
	}
	return discoveryXML(200, strings.Replace(body, "%t", tags, 1))
}

// Each reader reports whether it saw the tags and which manager they name,
// never the tags.
func TestInventoryVettedManagers(t *testing.T) {
	covered := map[string]bool{
		// Tested on their own.
		"aws_vpc": true, "aws_subnet": true, "aws_security_group": true, "aws_db_instance": true, "aws_rds_cluster": true,
		"aws_eks_pod_identity_association": true, "aws_secretsmanager_secret": true, "aws_efs_file_system": true,
		// The list responses have no tags.
		"aws_iam_role": true, "aws_iam_policy": true, "aws_kms_alias": true, "aws_route53_zone": true,
	}
	for kind := range inventoryTagReads {
		covered[kind] = true // Tested with --inspect-managers.
	}
	for _, reader := range vettedReaders() {
		covered[reader.kind] = true
		ownership, owner := "account", "caller-account"
		if reader.unowned {
			ownership, owner = "unknown", inventory.OwnerUnverified
		}
		for _, tc := range []struct {
			name, state, key, ownership string
			evidence                    []string
		}{
			{"not reported", "", "", ownership, []string{owner}},
			{"untagged", "untagged", "", ownership, []string{owner, inventory.TagsInspected}},
			{"ordinary", "tagged", "team", ownership, []string{owner, inventory.TagsInspected}},
			{"unfamiliar", "tagged", "managed-by", ownership, []string{owner}},
			{"stack", "tagged", "aws:cloudformation:stack-id", "external", []string{"cloudformation-stack-tag"}},
			{"controller", "tagged", "services.k8s.aws/namespace", "external", []string{"kubernetes-controller-tag"}},
		} {
			if reader.strict && tc.state == "" {
				continue
			}
			t.Run(reader.kind+"/"+tc.name, func(t *testing.T) {
				cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
					if strings.HasPrefix(r.URL.Host, "sts.") {
						return discoveryXML(200, inventoryIdentity)
					}
					return reader.respond(t, r, tc.state, tc.key)
				})
				s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{reader.kind})
				if err != nil {
					t.Fatal(err)
				}
				c := s.Collections[0]
				if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership || !slices.Equal(c.Resources[0].Evidence, tc.evidence) {
					t.Fatalf("%+v", c)
				}
				if raw, err := json.Marshal(s); err != nil || strings.Contains(string(raw), "private-response") {
					t.Fatal("exported a tag value", err)
				}
			})
		}
	}
	for _, kind := range inventory.Kinds() {
		if canImport, canMove := adoption.ProposalEligibility(kind); (canImport || canMove) && !covered[kind] {
			t.Errorf("%s: test how discovery detects another manager", kind)
		}
	}
}

// Some services name what they create instead of tagging it.
func TestInventoryServiceNames(t *testing.T) {
	for kind, names := range map[string][2]string{
		"aws_rds_cluster_instance": {"node", "application-autoscaling-61aabbcc-4e2f-4c65-b620-ab7421abc123"},
		"aws_autoscaling_group":    {"pool", "CodeDeploy_blue_d-ABCDEF123"},
	} {
		for _, reader := range vettedReaders() {
			if reader.kind != kind {
				continue
			}
			c := dataScan(t, kind, func(_ *http.Request) (*http.Response, error) {
				body := strings.ReplaceAll(strings.Replace(reader.responses[""], "%t", reader.empty, 1), names[0], names[1])
				return discoveryXML(200, body)
			})
			if len(c.Resources) != 1 || c.Resources[0].ID != names[1] || c.Resources[0].Ownership != "external" {
				t.Fatalf("%s: %+v", kind, c)
			}
		}
	}
}
