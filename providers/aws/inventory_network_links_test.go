// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryNetworkScopedLinks(t *testing.T) {
	for _, tc := range []struct {
		kind, body, field, value string
		link                     inventory.Link
	}{
		{"aws_nat_gateway", `<DescribeNatGatewaysResponse><natGatewaySet><item><natGatewayId>nat-12345678</natGatewayId><availabilityMode>regional</availabilityMode><natGatewayAddressSet><item><networkInterfaceId>eni-12345678</networkInterfaceId><privateIp>private-response</privateIp></item><item><networkInterfaceId>eni-12345678</networkInterfaceId></item></natGatewayAddressSet></item></natGatewaySet></DescribeNatGatewaysResponse>`, "address_count", "2", inventory.Link{Relation: "interface", Type: "aws_network_interface", ID: "eni-12345678", Inferred: true}},
		{"aws_vpc_security_group_ingress_rule", `<DescribeSecurityGroupRulesResponse><securityGroupRuleSet><item><securityGroupRuleId>sgr-12345678</securityGroupRuleId><groupId>sg-12345678</groupId><isEgress>false</isEgress><referencedGroupInfo><groupId>sg-22222222</groupId><userId>222222222222</userId><vpcId>vpc-22222222</vpcId><peeringStatus>active</peeringStatus></referencedGroupInfo></item></securityGroupRuleSet></DescribeSecurityGroupRulesResponse>`, "peering_status", "active", inventory.Link{Relation: "peer-vpc", Type: "aws_vpc", ID: "vpc-22222222", Inferred: true}},
		{"aws_vpc_endpoint", `<DescribeVpcEndpointsResponse><vpcEndpointSet><item><vpcEndpointId>vpce-12345678</vpcEndpointId><serviceName>com.amazonaws.vpce.us-west-2.vpce-svc-12345678</serviceName><serviceRegion>us-west-2</serviceRegion><privateDnsEnabled>false</privateDnsEnabled><networkInterfaceIdSet><item>eni-12345678</item></networkInterfaceIdSet></item></vpcEndpointSet></DescribeVpcEndpointsResponse>`, "private_dns_enabled", "false", inventory.Link{Relation: "service", Type: "aws_vpc_endpoint_service", ID: "vpce-svc-12345678", Region: "us-west-2", Inferred: true}},
		{"aws_ec2_transit_gateway_vpc_attachment", `<DescribeTransitGatewayAttachmentsResponse><transitGatewayAttachments><item><transitGatewayAttachmentId>tgw-attach-12345678</transitGatewayAttachmentId><state>available</state><resourceType>vpc</resourceType><resourceId>vpc-12345678</resourceId><resourceOwnerId>123456789012</resourceOwnerId><transitGatewayId>tgw-12345678</transitGatewayId><transitGatewayOwnerId>222222222222</transitGatewayOwnerId><association><state>associated</state><transitGatewayRouteTableId>` + testTransitTable + `</transitGatewayRouteTableId></association></item></transitGatewayAttachments></DescribeTransitGatewayAttachmentsResponse>`, "association_state", "associated", inventory.Link{Relation: "association", Type: transitGatewayRouteTableResourceType, ID: testTransitTable, Account: "222222222222"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := scanNetworkFixture(t, tc.kind, func(*http.Request) (*http.Response, error) { return discoveryXML(200, tc.body) })
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			if r.Config[tc.field] != tc.value || !slices.Contains(r.Links, tc.link) {
				t.Fatal(r)
			}
			if tc.kind == "aws_vpc_endpoint" && !slices.Contains(r.Links, inventory.Link{Relation: "interface", Type: "aws_network_interface", ID: "eni-12345678", Inferred: true}) {
				t.Fatal(r)
			}
		})
	}
}

func TestInventoryNetworkDelegation(t *testing.T) {
	c := scanNetworkFixture(t, "aws_route53_record", func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/hostedzone") {
			return discoveryXML(200, `<ListHostedZonesResponse><HostedZones><HostedZone><Id>Z123</Id><Name>example.org.</Name><Config><PrivateZone>false</PrivateZone></Config></HostedZone></HostedZones></ListHostedZonesResponse>`)
		}
		return discoveryXML(200, `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>EXAMPLE.org.</Name><Type>NS</Type></ResourceRecordSet><ResourceRecordSet><Name>sub.example.org.</Name><Type>NS</Type><ResourceRecords><ResourceRecord><Value>private-response</Value></ResourceRecord></ResourceRecords></ResourceRecordSet></ResourceRecordSets></ListResourceRecordSetsResponse>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 2 || slices.Contains(c.Resources[0].Evidence, "delegation-ns") || !slices.Contains(c.Resources[1].Evidence, "delegation-ns") || c.Resources[1].Ownership != "unknown" || len(c.Resources[1].Links) != 1 {
		t.Fatal(c)
	}
}

func TestInventoryLBPrivateLink(t *testing.T) {
	c := scanTestELB(t, "aws_lb", func(action string, v url.Values) string {
		switch action {
		case "DescribeLoadBalancers":
			return strings.NewReplacer("app/", "net/", "<Type>application</Type>", `<Type>network</Type><EnforceSecurityGroupInboundRulesOnPrivateLinkTraffic>off</EnforceSecurityGroupInboundRulesOnPrivateLinkTraffic>`, "</SubnetId>", `</SubnetId><LoadBalancerAddresses><member><AllocationId>eipalloc-12345678</AllocationId><IpAddress>private-value</IpAddress></member></LoadBalancerAddresses>`).Replace(testELBLBs)
		case "DescribeTags":
			return testELBTags(v.Get("ResourceArns.member.1"), "")
		}
		return ""
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Config["private_link_inbound_rules"] != "off" || !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "allocation", Type: "aws_eip", ID: "eipalloc-12345678", Inferred: true}) {
		t.Fatal(c)
	}
}

func TestInventoryNetworkGatewayControllers(t *testing.T) {
	for _, tc := range []struct {
		name, tags, ownership string
		evidence              []string
	}{
		{"tags not reported", ``, "account", []string{"caller-account"}},
		{"untagged", `<tagSet/>`, "account", []string{"caller-account", inventory.TagsInspected}},
		{"CloudFormation", `<tagSet><item><key>aws:cloudformation:stack-id</key><value>private-response</value></item></tagSet>`, "external", []string{"cloudformation-stack-tag"}},
		{"Cluster API", `<tagSet><item><key>sigs.k8s.io/cluster-api-provider-aws/cluster/private-response</key><value>owned</value></item></tagSet>`, "external", []string{"kubernetes-controller-tag"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := scanNetworkFixture(t, "aws_internet_gateway", func(*http.Request) (*http.Response, error) {
				return discoveryXML(200, `<DescribeInternetGatewaysResponse><internetGatewaySet><item><internetGatewayId>igw-12345678</internetGatewayId><ownerId>123456789012</ownerId>`+tc.tags+`</item></internetGatewaySet></DescribeInternetGatewaysResponse>`)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership || !slices.Equal(c.Resources[0].Evidence, tc.evidence) {
				t.Fatal(c)
			}
		})
	}
}
