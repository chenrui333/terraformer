// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func scanNetworkFixture(t *testing.T, kind string, fn discoveryHTTPClient) inventory.Collection {
	t.Helper()
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		return fn(r)
	})
	spec, ok := inventory.Lookup(kind)
	global := strings.HasPrefix(kind, "aws_route53_")
	if !ok || spec.Global != global || spec.ImportByID && kind != "aws_route53_zone" && kind != "aws_internet_gateway" {
		t.Fatalf("unsafe network capability: %s", kind)
	}
	region := cfg.Region
	if global {
		region = "global"
	}
	snapshot, err := scanInventory(t.Context(), cfg, region, []string{kind})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(data), "private-response") {
		t.Fatal("unsafe snapshot projection")
	}
	c := snapshot.Collections[0]
	for _, r := range c.Resources {
		for k := range r.Config {
			if !slices.Contains(spec.Fields, k) {
				t.Fatalf("unexpected field %q", k)
			}
		}
	}
	return c
}

func TestInventoryNetworkEC2(t *testing.T) {
	const table = `<routeTableId>rtb-01234567</routeTableId><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId>
 <associationSet><item><main>true</main></item><item><main>false</main><associationState><state>associated</state></associationState><routeTableAssociationId>rtbassoc-12345678</routeTableAssociationId><subnetId>subnet-12345678</subnetId></item></associationSet>
 <routeSet><item><gatewayId>local</gatewayId></item><item><natGatewayId>nat-12345678</natGatewayId></item><item><transitGatewayId>tgw-12345678</transitGatewayId></item></routeSet>`
	const rules = `<groupId>sg-12345678</groupId><groupOwnerId>123456789012</groupOwnerId><securityGroupRuleId>sgr-12345678</securityGroupRuleId><isEgress>false</isEgress><referencedGroupInfo><groupId>sg-22222222</groupId><userId>222222222222</userId><vpcPeeringConnectionId>pcx-22222222</vpcPeeringConnectionId></referencedGroupInfo><description>private-response</description></item>
 <item><groupId>sg-12345678</groupId><groupOwnerId>123456789012</groupOwnerId><securityGroupRuleId>sgr-87654321</securityGroupRuleId><isEgress>true</isEgress><cidrIpv4>0.0.0.0/0</cidrIpv4>`
	for _, tc := range []struct {
		kind, action, set, body, ownership, id string
		links                                  int
		target, owner, region                  string
	}{
		{"aws_route_table", "DescribeRouteTables", "routeTableSet",
			table,
			"external", "rtb-01234567", 3, "tgw-12345678", "", ""},
		{"aws_route_table_association", "DescribeRouteTables", "routeTableSet",
			table,
			"account", "rtbassoc-12345678", 2, "subnet-12345678", "123456789012", ""},
		{"aws_egress_only_internet_gateway", "DescribeEgressOnlyInternetGateways", "egressOnlyInternetGatewaySet",
			`<egressOnlyInternetGatewayId>eigw-12345678</egressOnlyInternetGatewayId><attachmentSet><item><vpcId>vpc-12345678</vpcId></item></attachmentSet>`,
			"unknown", "eigw-12345678", 1, "vpc-12345678", "", ""},
		{"aws_internet_gateway", "DescribeInternetGateways", "internetGatewaySet",
			`<internetGatewayId>igw-12345678</internetGatewayId><ownerId>222222222222</ownerId><attachmentSet><item><vpcId>vpc-12345678</vpcId></item></attachmentSet>`,
			"external", "igw-12345678", 1, "vpc-12345678", "222222222222", ""},
		{"aws_eip", "DescribeAddresses", "addressesSet",
			`<allocationId>eipalloc-12345678</allocationId><serviceManaged>alb</serviceManaged><networkInterfaceId>eni-12345678</networkInterfaceId><networkInterfaceOwnerId>222222222222</networkInterfaceOwnerId>`,
			"external", "eipalloc-12345678", 1, "eni-12345678", "222222222222", ""},
		{"aws_nat_gateway", "DescribeNatGateways", "natGatewaySet",
			`<natGatewayId>nat-12345678</natGatewayId><subnetId>subnet-12345678</subnetId><natGatewayAddressSet><item><allocationId>eipalloc-12345678</allocationId></item></natGatewayAddressSet>`,
			"unknown", "nat-12345678", 2, "eipalloc-12345678", "", ""},
		{"aws_network_acl", "DescribeNetworkAcls", "networkAclSet",
			`<networkAclId>acl-12345678</networkAclId><ownerId>123456789012</ownerId><vpcId>vpc-12345678</vpcId><default>true</default>`,
			"external", "acl-12345678", 1, "vpc-12345678", "123456789012", ""},
		{"aws_vpc_security_group_ingress_rule", "DescribeSecurityGroupRules", "securityGroupRuleSet",
			rules,
			"unknown", "sgr-12345678", 3, "sg-22222222", "222222222222", ""},
		{"aws_vpc_security_group_egress_rule", "DescribeSecurityGroupRules", "securityGroupRuleSet",
			rules,
			"unknown", "sgr-87654321", 1, "sg-12345678", "123456789012", ""},
		{"aws_ec2_managed_prefix_list", "DescribeManagedPrefixLists", "prefixListSet",
			`<prefixListId>pl-12345678</prefixListId><ownerId>AWS</ownerId>`,
			"external", "pl-12345678", 0, "", "", ""},
		{"aws_vpc_endpoint", "DescribeVpcEndpoints", "vpcEndpointSet",
			`<vpcEndpointId>vpce-12345678</vpcEndpointId><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId><requesterManaged>true</requesterManaged><policyDocument>private-response</policyDocument>`,
			"external", "vpce-12345678", 1, "vpc-12345678", "", ""},
		{"aws_vpc_endpoint_service", "DescribeVpcEndpointServiceConfigurations", "serviceConfigurationSet",
			`<serviceId>vpce-svc-12345678</serviceId><serviceState>Available</serviceState><networkLoadBalancerArnSet><item>arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/net/test/1234567890abcdef</item></networkLoadBalancerArnSet>`,
			"account", "vpce-svc-12345678", 1, "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/net/test/1234567890abcdef", "123456789012", "us-east-1"},
		{"aws_vpc_peering_connection", "DescribeVpcPeeringConnections", "vpcPeeringConnectionSet",
			`<vpcPeeringConnectionId>pcx-12345678</vpcPeeringConnectionId><status><code>active</code></status><requesterVpcInfo><vpcId>vpc-22222222</vpcId><region>us-west-1</region><ownerId>222222222222</ownerId></requesterVpcInfo><accepterVpcInfo><vpcId>vpc-12345678</vpcId><region>us-east-1</region><ownerId>123456789012</ownerId></accepterVpcInfo>`,
			"external", "pcx-12345678", 2, "vpc-22222222", "222222222222", "us-west-1"},
		{"aws_ec2_transit_gateway", "DescribeTransitGateways", "transitGatewaySet",
			`<transitGatewayId>tgw-12345678</transitGatewayId><ownerId>222222222222</ownerId>`,
			"external", "tgw-12345678", 0, "", "", ""},
		{"aws_ec2_transit_gateway_vpc_attachment", "DescribeTransitGatewayAttachments", "transitGatewayAttachments",
			`<transitGatewayAttachmentId>tgw-attach-12345678</transitGatewayAttachmentId><state>available</state><resourceType>vpc</resourceType><resourceId>vpc-12345678</resourceId><resourceOwnerId>123456789012</resourceOwnerId><transitGatewayId>tgw-12345678</transitGatewayId><transitGatewayOwnerId>222222222222</transitGatewayOwnerId>`,
			"account", "tgw-attach-12345678", 2, "tgw-12345678", "222222222222", ""},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := scanNetworkFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil || r.Form.Get("Action") != tc.action {
					t.Fatal("unexpected EC2 request")
				}
				if tc.action == "DescribeTransitGatewayAttachments" && r.Form.Get("Filter.1.Value.1") != "vpc" {
					t.Fatal("missing attachment filter")
				}
				return discoveryXML(200, "<"+tc.action+"Response><"+tc.set+"><item>"+tc.body+"</item></"+tc.set+"></"+tc.action+"Response>")
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			item := c.Resources[0]
			if item.Ownership != tc.ownership || item.ID != tc.id || len(item.Links) != tc.links {
				t.Fatal(item)
			}
			// A foreign interface, peer or gateway does not change the owner
			// of the local allocation, rule or attachment.
			wantOwner := ""
			switch tc.kind {
			case "aws_internet_gateway", "aws_vpc_peering_connection", "aws_ec2_transit_gateway":
				wantOwner = "222222222222"
			}
			if item.OwnerAccount != wantOwner {
				t.Fatalf("owner scope = %q, want %q", item.OwnerAccount, wantOwner)
			}
			for _, l := range item.Links {
				if l.Inferred != (l.Account == "") || l.Relation == "peering" && !l.Inferred {
					t.Fatalf("incorrect target scope: %+v", l)
				}
			}
			if tc.target != "" && !slices.ContainsFunc(item.Links, func(l inventory.Link) bool {
				return l.ID == tc.target && l.Account == tc.owner && l.Region == tc.region
			}) {
				t.Fatal(item.Links)
			}
		})
	}
}

func TestInventoryNetworkOwnershipScope(t *testing.T) {
	const peer = `<DescribeVpcPeeringConnectionsResponse><vpcPeeringConnectionSet><item>
	<vpcPeeringConnectionId>pcx-12345678</vpcPeeringConnectionId><status><code>active</code></status>
	<requesterVpcInfo><vpcId>vpc-11111111</vpcId><region>us-west-1</region><ownerId>123456789012</ownerId></requesterVpcInfo>
	<accepterVpcInfo><vpcId>vpc-22222222</vpcId><region>us-east-1</region><ownerId>123456789012</ownerId></accepterVpcInfo>
	</item></vpcPeeringConnectionSet></DescribeVpcPeeringConnectionsResponse>`
	local := strings.Replace(peer, "us-west-1", "us-east-1", 1)
	for _, tc := range []struct{ kind, body, evidence string }{
		{"aws_vpc_peering_connection", peer, "accepter-side"},
		{"aws_vpc_peering_connection", strings.Replace(local, "active", "failed", 1), "not-active"},
		{"aws_ec2_transit_gateway", `<DescribeTransitGatewaysResponse><transitGatewaySet><item>
		<transitGatewayId>tgw-12345678</transitGatewayId><ownerId>123456789012</ownerId><state>deleted</state>
		</item></transitGatewaySet></DescribeTransitGatewaysResponse>`, "not-active"},
		{"aws_ec2_transit_gateway_vpc_attachment", `<DescribeTransitGatewayAttachmentsResponse><transitGatewayAttachments><item>
		<transitGatewayAttachmentId>tgw-attach-12345678</transitGatewayAttachmentId><resourceType>vpc</resourceType>
		<resourceId>vpc-12345678</resourceId><resourceOwnerId>123456789012</resourceOwnerId>
		<transitGatewayId>tgw-12345678</transitGatewayId><transitGatewayOwnerId>222222222222</transitGatewayOwnerId><state>failed</state>
		</item></transitGatewayAttachments></DescribeTransitGatewayAttachmentsResponse>`, "not-active"},
	} {
		t.Run(tc.kind+"/"+tc.evidence, func(t *testing.T) {
			c := scanNetworkFixture(t, tc.kind, func(*http.Request) (*http.Response, error) { return discoveryXML(200, tc.body) })
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" || !slices.Equal(c.Resources[0].Evidence, []string{tc.evidence}) {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryNetworkInactiveObjects(t *testing.T) {
	for _, tc := range []struct{ kind, body string }{
		{"aws_vpc_endpoint", `<DescribeVpcEndpointsResponse><vpcEndpointSet><item><vpcEndpointId>vpce-12345678</vpcEndpointId><ownerId>123456789012</ownerId><requesterManaged>false</requesterManaged><state>deleted</state></item></vpcEndpointSet></DescribeVpcEndpointsResponse>`},
		{"aws_vpc_endpoint_service", `<DescribeVpcEndpointServiceConfigurationsResponse><serviceConfigurationSet><item><serviceId>vpce-svc-12345678</serviceId><serviceState>Failed</serviceState></item></serviceConfigurationSet></DescribeVpcEndpointServiceConfigurationsResponse>`},
		{"aws_ec2_managed_prefix_list", `<DescribeManagedPrefixListsResponse><prefixListSet><item><prefixListId>pl-12345678</prefixListId><ownerId>123456789012</ownerId><state>delete-complete</state></item></prefixListSet></DescribeManagedPrefixListsResponse>`},
		{"aws_route_table_association", `<DescribeRouteTablesResponse><routeTableSet><item><routeTableId>rtb-12345678</routeTableId><ownerId>123456789012</ownerId><vpcId>vpc-12345678</vpcId><associationSet><item><main>false</main><subnetId>subnet-12345678</subnetId><routeTableAssociationId>rtbassoc-12345678</routeTableAssociationId><associationState><state>disassociated</state></associationState></item></associationSet></item></routeTableSet></DescribeRouteTablesResponse>`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := scanNetworkFixture(t, tc.kind, func(*http.Request) (*http.Response, error) { return discoveryXML(200, tc.body) })
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" || !slices.Contains(c.Resources[0].Evidence, "not-active") {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryNetworkPrivateLinkInvalidTarget(t *testing.T) {
	for _, id := range []string{testELB, strings.Replace(testELB, "app/", "net/", 1) + "/extra", strings.ReplaceAll(strings.Replace(testELB, "app/", "net/", 1), "us-east-1", "us-west-2")} {
		c := scanNetworkFixture(t, "aws_vpc_endpoint_service", func(*http.Request) (*http.Response, error) {
			return discoveryXML(200, `<DescribeVpcEndpointServiceConfigurationsResponse><serviceConfigurationSet><item><serviceId>vpce-svc-12345678</serviceId><serviceState>Available</serviceState><networkLoadBalancerArnSet><item>`+id+`</item></networkLoadBalancerArnSet></item></serviceConfigurationSet></DescribeVpcEndpointServiceConfigurationsResponse>`)
		})
		if c.Status != inventory.Incomplete || len(c.Resources) != 1 || len(c.Resources[0].Links) != 0 {
			t.Error(c)
		}
	}
}

func TestInventoryNetworkDeniedFirstZone(t *testing.T) {
	c := scanNetworkFixture(t, "aws_route53_record", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/2013-04-01/hostedzone":
			return discoveryXML(200, `<ListHostedZonesResponse><HostedZones><HostedZone><Id>Z123</Id><Name>example.org.</Name></HostedZone><HostedZone><Id>Z456</Id><Name>example.net.</Name></HostedZone></HostedZones></ListHostedZonesResponse>`)
		case "/2013-04-01/hostedzone/Z123/rrset":
			return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>private-response</Message></Error></ErrorResponse>`)
		case "/2013-04-01/hostedzone/Z456/rrset":
			return discoveryXML(200, `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>example.net.</Name><Type>A</Type></ResourceRecordSet></ResourceRecordSets></ListResourceRecordSetsResponse>`)
		}
		t.Fatal("unexpected zone request")
		return nil, nil
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "Z456/example.net/A" {
		t.Fatal(c)
	}
}

func TestInventoryNetworkRAMPartial(t *testing.T) {
	calls := 0
	c := scanNetworkFixture(t, "aws_ram_resource_share", func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return discoveryXML(200, `{"resourceShares":[{"resourceShareArn":"arn:aws:ram:us-east-1:123456789012:resource-share/12345678-abcd-1234-abcd-123456789012","owningAccountId":"123456789012","featureSet":"STANDARD","status":"DELETED"}]}`)
		}
		return discoveryXML(403, `{"__type":"AccessDeniedException","message":"private-response"}`)
	})
	if calls != 2 || c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" || !slices.Equal(c.Resources[0].Evidence, []string{"not-active"}) {
		t.Fatal(c)
	}
}

func TestInventoryNetworkDNSPartial(t *testing.T) {
	const zone = `<HostedZone><Id>/hostedzone/Z123</Id><Name>example.org.</Name></HostedZone>`
	const next = `<ListResourceRecordSetsResponse><ResourceRecordSets/><IsTruncated>true</IsTruncated><NextRecordName>www.example.org.</NextRecordName><NextRecordType>A</NextRecordType></ListResourceRecordSetsResponse>`
	for _, mode := range []string{"second-zone", "later-page", "repeat"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c := scanNetworkFixture(t, "aws_route53_record", func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/hostedzone") {
					zones := zone
					if mode == "second-zone" {
						zones += strings.Replace(zone, "Z123", "Z456", 1)
					}
					return discoveryXML(200, "<ListHostedZonesResponse><HostedZones>"+zones+"</HostedZones><IsTruncated>false</IsTruncated></ListHostedZonesResponse>")
				}
				calls++
				if calls > 2 {
					t.Fatal("unbounded DNS cursor")
				}
				if mode == "second-zone" && calls == 1 {
					return discoveryXML(200, `<ListResourceRecordSetsResponse><ResourceRecordSets/><IsTruncated>false</IsTruncated></ListResourceRecordSetsResponse>`)
				}
				if calls == 1 || mode == "repeat" {
					return discoveryXML(200, next)
				}
				return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>private-response</Message></Error></ErrorResponse>`)
			})
			if calls != 2 || c.Status != inventory.Incomplete {
				t.Fatal(calls, c)
			}
		})
	}
}

func TestInventoryNetworkRAM(t *testing.T) {
	calls := 0
	c := scanNetworkFixture(t, "aws_ram_resource_share", func(r *http.Request) (*http.Response, error) {
		var in struct{ ResourceOwner, NextToken string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Fatal(err)
		}
		calls++
		switch calls {
		case 1:
			if in.ResourceOwner != "SELF" {
				t.Fatal(in)
			}
			return discoveryXML(200, `{"resourceShares":[],"nextToken":"next"}`)
		case 2:
			if in.NextToken != "next" || in.ResourceOwner != "SELF" {
				t.Fatal(in)
			}
			return discoveryXML(200, `{"resourceShares":[{"resourceShareArn":"arn:aws:ram:us-east-1:123456789012:resource-share/12345678-abcd-1234-abcd-123456789012","owningAccountId":"123456789012","name":"private-response","featureSet":"STANDARD","status":"ACTIVE","allowExternalPrincipals":false}]}`)
		default:
			if calls != 3 || in.NextToken != "" || in.ResourceOwner != "OTHER-ACCOUNTS" {
				t.Fatal(in)
			}
			return discoveryXML(200, `{"resourceShares":[{"resourceShareArn":"arn:aws:ram:us-east-1:222222222222:resource-share/12345678-abcd-1234-abcd-123456789012","owningAccountId":"222222222222","featureSet":"STANDARD","status":"ACTIVE"}]}`)
		}
	})
	if c.Status != inventory.Complete || len(c.Resources) != 2 || c.Resources[0].Ownership != "account" || c.Resources[0].Config["allow_external_principals"] != "false" || c.Resources[1].Ownership != "external" {
		t.Fatal(c)
	}
	if c.Resources[0].OwnerAccount != "" || c.Resources[1].OwnerAccount != "222222222222" || !slices.Equal(c.Resources[1].Evidence, []string{"foreign-account"}) {
		t.Fatal(c.Resources)
	}
}

func TestInventoryNetworkDNS(t *testing.T) {
	const zones = `<ListHostedZonesResponse><HostedZones><HostedZone><Id>/hostedzone/Z123</Id><Name>Example.org.</Name><Config><PrivateZone>true</PrivateZone><Comment>private-response</Comment></Config></HostedZone></HostedZones><IsTruncated>true</IsTruncated><NextMarker>next</NextMarker></ListHostedZonesResponse>`
	const linked = `<ListHostedZonesResponse><HostedZones><HostedZone><Id>/hostedzone/Z222</Id><Name>managed.example.org.</Name><LinkedService><ServicePrincipal>service.amazonaws.com</ServicePrincipal></LinkedService></HostedZone></HostedZones><IsTruncated>false</IsTruncated></ListHostedZonesResponse>`
	for _, kind := range []string{"aws_route53_zone", "aws_route53_record"} {
		t.Run(kind, func(t *testing.T) {
			records := 0
			c := scanNetworkFixture(t, kind, func(r *http.Request) (*http.Response, error) {
				q := r.URL.Query()
				switch r.URL.Path {
				case "/2013-04-01/hostedzone":
					if q.Get("marker") == "next" {
						return discoveryXML(200, linked)
					}
					return discoveryXML(200, zones)
				case "/2013-04-01/hostedzone/Z123/rrset":
					records++
					if records == 1 {
						return discoveryXML(200, `<ListResourceRecordSetsResponse><ResourceRecordSets>
 <ResourceRecordSet><Name>example.org.</Name><Type>SOA</Type></ResourceRecordSet>
 <ResourceRecordSet><Name>www.example.org.</Name><Type>TXT</Type><SetIdentifier>private-response-1</SetIdentifier><TTL>0</TTL><ResourceRecords><ResourceRecord><Value>private-response</Value></ResourceRecord></ResourceRecords></ResourceRecordSet>
 </ResourceRecordSets><IsTruncated>true</IsTruncated><NextRecordName>www.example.org.</NextRecordName><NextRecordType>TXT</NextRecordType><NextRecordIdentifier>private-response-2</NextRecordIdentifier></ListResourceRecordSetsResponse>`)
					}
					if records != 2 || q.Get("identifier") != "private-response-2" || q.Get("name") != "www.example.org." || q.Get("type") != "TXT" {
						t.Fatal("lost DNS cursor")
					}
					return discoveryXML(200, `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>www.example.org.</Name><Type>TXT</Type><SetIdentifier>private-response-2</SetIdentifier><TTL>0</TTL></ResourceRecordSet></ResourceRecordSets><IsTruncated>false</IsTruncated></ListResourceRecordSetsResponse>`)
				case "/2013-04-01/hostedzone/Z222/rrset":
					return discoveryXML(200, `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>managed.example.org.</Name><Type>A</Type></ResourceRecordSet></ResourceRecordSets><IsTruncated>false</IsTruncated></ListResourceRecordSetsResponse>`)
				default:
					t.Fatal("unexpected DNS path")
					return nil, nil
				}
			})
			rows := c.Resources
			if c.Status != inventory.Complete {
				t.Fatal(c)
			}
			if kind == "aws_route53_zone" {
				if records != 0 || len(rows) != 2 || rows[0].ID != "Z123" || rows[0].Config["private"] != "true" || rows[1].Ownership != "external" {
					t.Fatal(c)
				}
				return
			}
			if len(rows) != 4 || rows[0].Ownership != "external" || rows[3].Ownership != "external" || rows[1].ID == rows[2].ID {
				t.Fatal(c)
			}
			for _, r := range rows[1:3] {
				if r.Ownership != "unknown" || r.Config["ttl"] != "0" || len(r.Links) != 1 || r.Links[0].Region != "global" || r.Links[0].ID != "Z123" {
					t.Fatal(r)
				}
			}
		})
	}
}

func TestInventoryNetworkPartial(t *testing.T) {
	for _, mode := range []string{"malformed", "missing-id", "later-denied", "repeat", "denied"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c := scanNetworkFixture(t, "aws_nat_gateway", func(r *http.Request) (*http.Response, error) {
				calls++
				if err := r.ParseForm(); err != nil || calls == 2 && r.Form.Get("NextToken") != "cursor" {
					t.Fatal("missing NAT gateway continuation")
				}
				if calls > 2 {
					t.Fatal("repeated cursor")
				}
				if mode == "denied" || mode == "later-denied" && calls == 2 {
					return discoveryXML(403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>private-response</Message></Error></Errors></Response>`)
				}
				if mode == "malformed" {
					return discoveryXML(200, `<DescribeNatGatewaysResponse/>`)
				}
				if mode == "missing-id" {
					return discoveryXML(200, `<DescribeNatGatewaysResponse><natGatewaySet><item><state>available</state></item></natGatewaySet></DescribeNatGatewaysResponse>`)
				}
				return discoveryXML(200, `<DescribeNatGatewaysResponse><natGatewaySet/><nextToken>cursor</nextToken></DescribeNatGatewaysResponse>`)
			})
			if mode == "denied" {
				if c.Status != inventory.Denied || c.Permission != "ec2:DescribeNatGateways" {
					t.Fatal(c)
				}
				return
			}
			if c.Status != inventory.Incomplete {
				t.Fatal(c)
			}
		})
	}
}
