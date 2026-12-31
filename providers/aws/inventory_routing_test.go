// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	cbor "github.com/chenrui333/terraformer/internal/cbortest"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryRoutingGateways(t *testing.T) {
	for _, tc := range []struct{ kind, action, body, id string }{
		{"aws_vpn_gateway", "DescribeVpnGateways", `<vpnGatewaySet><item><vpnGatewayId>vgw-12345678</vpnGatewayId><state>available</state><type>ipsec.1</type><attachments><item><vpcId>vpc-12345678</vpcId><state>attached</state></item><item><vpcId>vpc-87654321</vpcId><state>detached</state></item></attachments></item></vpnGatewaySet>`, "vgw-12345678"},
		{"aws_customer_gateway", "DescribeCustomerGateways", `<customerGatewaySet><item><customerGatewayId>cgw-12345678</customerGatewayId><state>available</state><type>ipsec.1</type><deviceName>private-response</deviceName><ipAddress>private-response</ipAddress></item></customerGatewaySet>`, "cgw-12345678"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := scanNetworkFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				if r.FormValue("Action") != tc.action {
					t.Fatal("unexpected VPN request")
				}
				return discoveryXML(200, "<"+tc.action+"Response>"+tc.body+"</"+tc.action+"Response>")
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != tc.id || c.Resources[0].Ownership != "unknown" || c.Resources[0].Config["state"] != "available" {
				t.Fatal(c)
			}
			if tc.kind == "aws_vpn_gateway" && !slices.Equal(c.Resources[0].Links, []inventory.Link{{Relation: "vpc", Type: "aws_vpc", ID: "vpc-12345678", Inferred: true}}) {
				t.Fatal(c.Resources[0].Links)
			}
		})
	}
}

func TestInventoryRoutingPrivateLink(t *testing.T) {
	const topic = "arn:aws:sns:us-east-1:222222222222:alerts"
	c := scanNetworkFixture(t, "aws_vpc_endpoint_connection_notification", func(r *http.Request) (*http.Response, error) {
		if r.FormValue("Action") != "DescribeVpcEndpointConnectionNotifications" {
			t.Fatal("unexpected PrivateLink request")
		}
		if r.FormValue("NextToken") == "page2" {
			return discoveryXML(200, `<DescribeVpcEndpointConnectionNotificationsResponse><connectionNotificationSet/><nextToken>page2</nextToken></DescribeVpcEndpointConnectionNotificationsResponse>`)
		}
		return discoveryXML(200, `<DescribeVpcEndpointConnectionNotificationsResponse><connectionNotificationSet><item><connectionNotificationId>vpce-nfn-0123456789abcdef0</connectionNotificationId><connectionNotificationArn>`+topic+`</connectionNotificationArn><connectionNotificationState>Enabled</connectionNotificationState><serviceId>vpce-svc-12345678</serviceId></item></connectionNotificationSet><nextToken>page2</nextToken></DescribeVpcEndpointConnectionNotificationsResponse>`)
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "topic", Type: "aws_sns_topic", ID: topic, Region: "us-east-1", Account: "222222222222"}) || !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "service", Type: "aws_vpc_endpoint_service", ID: "vpce-svc-12345678", Inferred: true}) {
		t.Fatal(c)
	}
}

func TestInventoryRoutingRoute53(t *testing.T) {
	const id = "abcde123-1234-1234-1234-123456789012"
	const child = "fbcde123-1234-1234-1234-123456789012"
	for _, tc := range []struct{ kind, body, wantID, target string }{
		{route53HealthCheckResourceType, `<ListHealthChecksResponse><HealthChecks><HealthCheck><Id>` + id + `</Id><HealthCheckConfig><Type>CALCULATED</Type><ChildHealthChecks><ChildHealthCheck>` + child + `</ChildHealthCheck></ChildHealthChecks><SearchString>private-response</SearchString></HealthCheckConfig></HealthCheck></HealthChecks><IsTruncated>false</IsTruncated></ListHealthChecksResponse>`, id, child},
		{route53QueryLogResourceType, `<ListQueryLoggingConfigsResponse><QueryLoggingConfigs><QueryLoggingConfig><Id>` + id + `</Id><HostedZoneId>/hostedzone/Z123</HostedZoneId><CloudWatchLogsLogGroupArn>arn:aws:logs:us-east-1:123456789012:log-group:/aws/dns</CloudWatchLogsLogGroupArn></QueryLoggingConfig></QueryLoggingConfigs></ListQueryLoggingConfigsResponse>`, id, "Z123"},
		{route53DelegationSetResourceType, `<ListReusableDelegationSetsResponse><DelegationSets><DelegationSet><Id>/delegationset/N123</Id><NameServers><NameServer>private-response</NameServer></NameServers></DelegationSet></DelegationSets><IsTruncated>false</IsTruncated></ListReusableDelegationSetsResponse>`, "N123", ""},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := scanNetworkFixture(t, tc.kind, func(*http.Request) (*http.Response, error) { return discoveryXML(200, tc.body) })
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != tc.wantID {
				t.Fatal(c)
			}
			if tc.target != "" && !slices.ContainsFunc(c.Resources[0].Links, func(l inventory.Link) bool { return l.ID == tc.target && l.Region == "global" }) {
				t.Fatal(c.Resources[0].Links)
			}
		})
	}
}

func TestInventoryRoutingIncomplete(t *testing.T) {
	for _, tc := range []struct{ kind, body string }{
		{route53HealthCheckResourceType, `<ListHealthChecksResponse><HealthChecks/><IsTruncated>true</IsTruncated></ListHealthChecksResponse>`},
		{route53DelegationSetResourceType, `<ListReusableDelegationSetsResponse><DelegationSets/><IsTruncated>false</IsTruncated><NextMarker>invalid</NextMarker></ListReusableDelegationSetsResponse>`},
		{"aws_vpn_gateway", `<DescribeVpnGatewaysResponse><vpnGatewaySet><item><vpnGatewayId>private-response</vpnGatewayId></item></vpnGatewaySet></DescribeVpnGatewaysResponse>`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := scanNetworkFixture(t, tc.kind, func(*http.Request) (*http.Response, error) { return discoveryXML(200, tc.body) })
			if c.Status != inventory.Incomplete || len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryRoutingFirewallScope(t *testing.T) {
	const prefix = "arn:aws:network-firewall:us-east-1:"
	const id = prefix + "123456789012:firewall/edge"
	c := scanNetworkFixture(t, nfwFirewall, func(r *http.Request) (*http.Response, error) {
		var body cbor.Map
		switch strings.TrimPrefix(r.URL.Path, "/service/NetworkFirewall_20201112/operation/") {
		case "ListFirewalls":
			body = cbor.Map{"Firewalls": cbor.List{cbor.Map{"FirewallArn": cbor.String(id)}}}
		case "DescribeFirewall":
			body = cbor.Map{"Firewall": cbor.Map{
				"FirewallArn":                  cbor.String(id),
				"FirewallPolicyArn":            cbor.String(prefix + "222222222222:firewall-policy/shared"),
				"TransitGatewayId":             cbor.String("tgw-12345678"),
				"TransitGatewayOwnerAccountId": cbor.String("333333333333"),
			}, "FirewallStatus": cbor.Map{"Status": cbor.String("PROVISIONING")}}
		default:
			t.Fatal(r.URL.Path)
		}
		return routingCBOR(body)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" {
		t.Fatal(c)
	}
	if !slices.Equal(c.Resources[0].Links, []inventory.Link{
		{Relation: "gateway", Type: "aws_ec2_transit_gateway", ID: "tgw-12345678", Account: "333333333333"},
		{Relation: "policy", Type: nfwPolicy, ID: prefix + "222222222222:firewall-policy/shared", Account: "222222222222", Region: "us-east-1"},
	}) {
		t.Fatal(c.Resources[0].Links)
	}
}

func routingCBOR(body cbor.Map) (*http.Response, error) {
	resp, err := discoveryXML(200, string(cbor.Encode(body)))
	resp.Header.Set("Smithy-Protocol", "rpc-v2-cbor")
	resp.Header.Set("Content-Type", "application/cbor")
	return resp, err
}

func TestInventoryRoutingFirewall(t *testing.T) {
	const prefix = "arn:aws:network-firewall:us-east-1:123456789012:"
	const firewall, policy, group = prefix + "firewall/edge", prefix + "firewall-policy/policy", prefix + "stateful-rulegroup/group"
	for _, tc := range []struct{ kind, id, target string }{
		{nfwFirewall, firewall, policy}, {nfwPolicy, policy, group}, {nfwGroup, group, ""},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := scanNetworkFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				var body cbor.Map
				switch strings.TrimPrefix(r.URL.Path, "/service/NetworkFirewall_20201112/operation/") {
				case "ListFirewalls":
					body = cbor.Map{"Firewalls": cbor.List{cbor.Map{"FirewallArn": cbor.String(firewall)}}}
				case "DescribeFirewall":
					body = cbor.Map{"Firewall": cbor.Map{"FirewallArn": cbor.String(firewall), "FirewallPolicyArn": cbor.String(policy), "VpcId": cbor.String("vpc-12345678"), "SubnetMappings": cbor.List{cbor.Map{"SubnetId": cbor.String("subnet-12345678")}}, "Description": cbor.String("private-response")}, "FirewallStatus": cbor.Map{"Status": cbor.String("READY")}}
				case "ListFirewallPolicies":
					body = cbor.Map{"FirewallPolicies": cbor.List{cbor.Map{"Arn": cbor.String(policy)}}}
				case "DescribeFirewallPolicy":
					body = cbor.Map{"FirewallPolicyResponse": cbor.Map{"FirewallPolicyArn": cbor.String(policy), "FirewallPolicyStatus": cbor.String("ACTIVE")}, "FirewallPolicy": cbor.Map{"StatefulRuleGroupReferences": cbor.List{cbor.Map{"ResourceArn": cbor.String(group)}}}}
				case "ListRuleGroups":
					body = cbor.Map{"RuleGroups": cbor.List{cbor.Map{"Arn": cbor.String(group)}}}
				default:
					t.Fatalf("unexpected firewall request: %s", r.URL.Path)
				}
				return routingCBOR(body)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != tc.id || c.Resources[0].Ownership != "account" {
				t.Fatal(c)
			}
			if tc.target != "" && !slices.ContainsFunc(c.Resources[0].Links, func(l inventory.Link) bool {
				return l.ID == tc.target && l.Account == "123456789012" && l.Region == "us-east-1"
			}) {
				t.Fatal(c.Resources[0].Links)
			}
		})
	}
}
