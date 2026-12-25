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

func TestInventoryEndpointPrincipals(t *testing.T) {
	calls := 0
	c := scanNetworkFixture(t, endpointPrincipalInventory, func(r *http.Request) (*http.Response, error) {
		calls++
		if err := r.ParseForm(); err != nil || calls > 4 {
			t.Fatal("invalid request")
		}
		if r.Form.Get("Action") == "DescribeVpcEndpointServiceConfigurations" {
			return discoveryXML(200, `<DescribeVpcEndpointServiceConfigurationsResponse><serviceConfigurationSet><item><serviceId>vpce-svc-00000000</serviceId><serviceState>Deleting</serviceState></item><item><serviceId>vpce-svc-11111111</serviceId><serviceState>Available</serviceState></item><item><serviceId>vpce-svc-22222222</serviceId><serviceState>Available</serviceState></item></serviceConfigurationSet></DescribeVpcEndpointServiceConfigurationsResponse>`)
		}
		if r.Form.Get("Action") != "DescribeVpcEndpointServicePermissions" {
			t.Fatal(r.Form)
		}
		switch r.Form.Get("ServiceId") {
		case "vpce-svc-11111111":
			return discoveryXML(403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>private-response</Message></Error></Errors></Response>`)
		case "vpce-svc-22222222":
			if r.Form.Get("NextToken") == "" {
				return discoveryXML(200, `<DescribeVpcEndpointServicePermissionsResponse><allowedPrincipals/><nextToken>next</nextToken></DescribeVpcEndpointServicePermissionsResponse>`)
			}
		default:
			t.Fatal(r.Form)
		}
		return discoveryXML(200, `<DescribeVpcEndpointServicePermissionsResponse><allowedPrincipals><item><principalType>Role</principalType><principal>arn:aws:iam::222222222222:role/private-response</principal><permissionType>vpc-endpoint</permissionType></item></allowedPrincipals></DescribeVpcEndpointServicePermissionsResponse>`)
	})
	if calls != 4 || c.Status != inventory.Incomplete || len(c.Resources) != 1 {
		t.Fatal(c)
	}
	a := c.Resources[0]
	if a.Config["principal_account"] != "222222222222" || a.Config["permission_type"] != "vpc-endpoint" || len(a.Links) != 1 || a.Links[0].ID != "vpce-svc-22222222" {
		t.Fatal(a)
	}
}

func TestInventoryShareAssociations(t *testing.T) {
	const share = "arn:aws:ram:us-east-1:123456789012:resource-share/12345678-abcd-1234-abcd-123456789012"
	for _, tc := range []struct{ kind, typ, entity string }{{ramResource, "RESOURCE", "arn:aws:ec2:us-east-1:123456789012:subnet/subnet-12345678"}, {ramPrincipal, "PRINCIPAL", "arn:aws:iam::222222222222:role/private-response"}} {
		t.Run(tc.kind, func(t *testing.T) {
			calls := 0
			c := scanNetworkFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				var in struct {
					ResourceOwner, ResourceShareStatus, AssociationType, AssociationStatus, NextToken string
					ResourceShareArns                                                                 []string
				}
				if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
					t.Fatal(err)
				}
				calls++
				if calls == 1 {
					if in.ResourceOwner != "SELF" || in.ResourceShareStatus != "ACTIVE" {
						t.Fatal(in)
					}
					return discoveryXML(200, `{"resourceShares":[{"resourceShareArn":"`+share+`","owningAccountId":"123456789012","featureSet":"STANDARD","status":"ACTIVE"},{"resourceShareArn":"`+strings.Replace(share, "123456789012:", "222222222222:", 1)+`","owningAccountId":"222222222222","featureSet":"STANDARD","status":"ACTIVE"}]}`)
				}
				if calls > 3 || in.AssociationType != tc.typ || in.AssociationStatus != "ASSOCIATED" || !slices.Equal(in.ResourceShareArns, []string{share}) {
					t.Fatal(in)
				}
				if calls == 2 {
					return discoveryXML(200, `{"resourceShareAssociations":[],"nextToken":"next"}`)
				}
				if in.NextToken != "next" {
					t.Fatal(in)
				}
				return discoveryXML(200, `{"resourceShareAssociations":[{"resourceShareArn":"`+share+`","associationType":"`+tc.typ+`","associatedEntity":"`+tc.entity+`","status":"ASSOCIATED","statusMessage":"private-response"}]}`)
			})
			if calls != 3 || c.Status != inventory.Incomplete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			a := c.Resources[0]
			if !slices.Contains(a.Links, inventory.Link{Relation: "share", Type: ramShare, ID: share, Account: "123456789012"}) {
				t.Fatal(a)
			}
			if tc.kind == ramResource && !slices.Contains(a.Links, inventory.Link{Relation: "resource", Type: "aws_subnet", ID: "subnet-12345678", Account: "123456789012", Region: "us-east-1"}) {
				t.Fatal(a)
			}
			if tc.kind == ramPrincipal && (a.Config["principal_account"] != "222222222222" || len(a.Links) != 1) {
				t.Fatal(a)
			}
		})
	}
}

func TestInventoryTransitPeerings(t *testing.T) {
	const peer = `<item><transitGatewayAttachmentId>tgw-attach-12345678</transitGatewayAttachmentId><state>available</state><requesterTgwInfo><transitGatewayId>tgw-12345678</transitGatewayId><ownerId>222222222222</ownerId><region>us-west-2</region></requesterTgwInfo><accepterTgwInfo><transitGatewayId>tgw-22222222</transitGatewayId><ownerId>123456789012</ownerId><region>us-east-1</region></accepterTgwInfo></item>`
	calls := 0
	c := scanNetworkFixture(t, transitGatewayPeeringAttachmentResourceType, func(r *http.Request) (*http.Response, error) {
		calls++
		if err := r.ParseForm(); err != nil || calls > 2 || r.Form.Get("Action") != "DescribeTransitGatewayPeeringAttachments" {
			t.Fatal(r.Form)
		}
		if calls == 1 {
			return discoveryXML(200, `<DescribeTransitGatewayPeeringAttachmentsResponse><transitGatewayPeeringAttachments>`+peer+`</transitGatewayPeeringAttachments><nextToken>next</nextToken></DescribeTransitGatewayPeeringAttachmentsResponse>`)
		}
		if r.Form.Get("NextToken") != "next" {
			t.Fatal(r.Form)
		}
		return discoveryXML(200, `<DescribeTransitGatewayPeeringAttachmentsResponse><transitGatewayPeeringAttachments>`+strings.NewReplacer("attach-12345678", "attach-22222222", "222222222222", "123456789012").Replace(peer)+strings.Replace(peer, "us-west-2", "", 1)+`</transitGatewayPeeringAttachments></DescribeTransitGatewayPeeringAttachmentsResponse>`)
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 2 || c.Resources[0].Ownership != "external" || c.Resources[1].Ownership != "unknown" {
		t.Fatal(c)
	}
	if !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "requester", Type: "aws_ec2_transit_gateway", ID: "tgw-12345678", Account: "222222222222", Region: "us-west-2"}) {
		t.Fatal(c)
	}
}
