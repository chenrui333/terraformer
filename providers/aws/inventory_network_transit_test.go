// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	testTransitTable      = "tgw-rtb-0123456789abcdef0"
	testTransitAttachment = "tgw-attach-0123456789abcdef0"
	testTransitTables     = `<DescribeTransitGatewayRouteTablesResponse><transitGatewayRouteTables><item>
	<transitGatewayRouteTableId>` + testTransitTable + `</transitGatewayRouteTableId><transitGatewayId>tgw-12345678</transitGatewayId>
	<defaultAssociationRouteTable>false</defaultAssociationRouteTable><defaultPropagationRouteTable>true</defaultPropagationRouteTable><state>available</state>
	</item></transitGatewayRouteTables></DescribeTransitGatewayRouteTablesResponse>`
	testTransitTarget = `<transitGatewayAttachmentId>` + testTransitAttachment + `</transitGatewayAttachmentId><resourceType>vpc</resourceType>`
)

func TestInventoryNetworkTransit(t *testing.T) {
	for _, tc := range []struct{ kind, action, child, suffix, field, value string }{
		{transitGatewayRouteTableResourceType, "", "", "", "default_association", "false"},
		{transitGatewayRouteTableAssociationResourceType, "GetTransitGatewayRouteTableAssociations", `<associations><item>` + testTransitTarget + `<state>associated</state></item></associations>`, "/" + testTransitAttachment, "state", "associated"},
		{transitGatewayRouteTablePropagationResourceType, "GetTransitGatewayRouteTablePropagations", `<transitGatewayRouteTablePropagations><item>` + testTransitTarget + `<state>enabled</state></item></transitGatewayRouteTablePropagations>`, "/" + testTransitAttachment, "resource_type", "vpc"},
		{transitGatewayRouteResourceType, "SearchTransitGatewayRoutes", `<routeSet><item><type>static</type><state>active</state><destinationCidrBlock>2001:db8::/64</destinationCidrBlock><transitGatewayAttachments><item>` + testTransitTarget + `</item></transitGatewayAttachments></item></routeSet>`, "/2001:db8::/64", "destination_cidr", "2001:db8::/64"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			calls := 0
			c := scanNetworkFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				calls++
				if err := r.ParseForm(); err != nil || calls > 4 {
					t.Fatal("invalid pagination")
				}
				action, token := r.Form.Get("Action"), r.Form.Get("NextToken")
				if action == "DescribeTransitGatewayRouteTables" {
					if calls == 1 && token == "" {
						return discoveryXML(200, `<DescribeTransitGatewayRouteTablesResponse><transitGatewayRouteTables/><nextToken>parent</nextToken></DescribeTransitGatewayRouteTablesResponse>`)
					}
					if token != "parent" {
						t.Fatal("wrong parent cursor")
					}
					return discoveryXML(200, testTransitTables)
				}
				if action != tc.action || r.Form.Get("TransitGatewayRouteTableId") != testTransitTable {
					t.Fatal("unexpected child read", action)
				}
				if action == "SearchTransitGatewayRoutes" && r.Form.Get("Filter.1.Value.1") != "static" {
					t.Fatal("missing static filter")
				}
				body := tc.child
				if calls == 3 && token == "" {
					set, _, _ := strings.Cut(tc.child, ">")
					body = set + `/><nextToken>child</nextToken>`
				} else if token != "child" {
					t.Fatal("wrong child cursor")
				}
				return discoveryXML(200, "<"+action+"Response>"+body+"</"+action+"Response>")
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			if r.ID != testTransitTable+tc.suffix || r.Config[tc.field] != tc.value || r.Ownership != "unknown" {
				t.Fatal(r)
			}
			if tc.action == "" {
				if r.Config["default_propagation"] != "true" || !slices.Contains(r.Links, inventory.Link{Relation: "gateway", Type: "aws_ec2_transit_gateway", ID: "tgw-12345678", Inferred: true}) {
					t.Fatal(r)
				}
			} else if !slices.Contains(r.Links, inventory.Link{Relation: "attachment", Type: "aws_ec2_transit_gateway_vpc_attachment", ID: testTransitAttachment, Inferred: true}) || !slices.Contains(r.Links, inventory.Link{Relation: "table", Type: transitGatewayRouteTableResourceType, ID: testTransitTable, Inferred: true}) {
				t.Fatal(r)
			}
		})
	}
}

func TestInventoryNetworkTransitPartial(t *testing.T) {
	for _, mode := range []string{"denied", "truncated", "repeat", "missing-list", "later-denied"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c := scanNetworkFixture(t, transitGatewayRouteResourceType, func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				if r.Form.Get("Action") == "DescribeTransitGatewayRouteTables" {
					return discoveryXML(200, testTransitTables)
				}
				calls++
				if calls > 2 {
					t.Fatal("unbounded route search")
				}
				if mode == "denied" || mode == "later-denied" && calls == 2 {
					return discoveryXML(403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>private-response</Message></Error></Errors></Response>`)
				}
				if mode == "missing-list" {
					return discoveryXML(200, `<SearchTransitGatewayRoutesResponse/>`)
				}
				if mode == "truncated" {
					return discoveryXML(200, `<SearchTransitGatewayRoutesResponse><routeSet><item><type>static</type><state>blackhole</state><destinationCidrBlock>0.0.0.0/0</destinationCidrBlock></item></routeSet><additionalRoutesAvailable>true</additionalRoutesAvailable></SearchTransitGatewayRoutesResponse>`)
				}
				return discoveryXML(200, `<SearchTransitGatewayRoutesResponse><routeSet/><nextToken>again</nextToken></SearchTransitGatewayRoutesResponse>`)
			})
			if c.Status != inventory.Incomplete || c.Permission != "" {
				t.Fatal(c)
			}
			if mode == "truncated" && (len(c.Resources) != 1 || c.Resources[0].Config["state"] != "blackhole" || len(c.Resources[0].Links) != 1) {
				t.Fatal(c)
			}
		})
	}
}
