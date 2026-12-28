// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type transitGatewayTableReader struct{}

func (transitGatewayTableReader) DescribeTransitGatewayRouteTables(context.Context, *ec2.DescribeTransitGatewayRouteTablesInput, ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayRouteTablesOutput, error) {
	return &ec2.DescribeTransitGatewayRouteTablesOutput{TransitGatewayRouteTables: []types.TransitGatewayRouteTable{
		{TransitGatewayId: aws.String("tgw-local"), TransitGatewayRouteTableId: aws.String("tgw-rtb-default"), State: types.TransitGatewayRouteTableStateAvailable, DefaultAssociationRouteTable: aws.Bool(true)},
		{TransitGatewayId: aws.String("tgw-local"), TransitGatewayRouteTableId: aws.String("tgw-rtb-propagation"), State: types.TransitGatewayRouteTableStateAvailable, DefaultPropagationRouteTable: aws.Bool(true)},
		{TransitGatewayId: aws.String("tgw-local"), TransitGatewayRouteTableId: aws.String("tgw-rtb-deleting"), State: types.TransitGatewayRouteTableStateDeleting},
		{TransitGatewayId: aws.String("tgw-local"), TransitGatewayRouteTableId: aws.String("tgw-rtb-custom"), State: types.TransitGatewayRouteTableStateAvailable},
		{TransitGatewayId: aws.String("tgw-foreign"), TransitGatewayRouteTableId: aws.String("tgw-rtb-foreign"), State: types.TransitGatewayRouteTableStateAvailable},
	}}, nil
}

func TestTransitGatewayDefaultRouteTables(t *testing.T) {
	output := captureDiscoveryLog(t)
	g, skips := TransitGatewayGenerator{}, &importreport.Skips{}
	g.CollectSkips(skips)
	if err := g.getTransitGatewayRouteTables(transitGatewayTableReader{}, map[string]struct{}{"tgw-local": {}}, nil); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, resource := range g.Resources {
		got = append(got, resource.InstanceState.ID)
	}
	// Associations and routes of a propagation-only default are imported, so
	// the table must be too.
	if want := []string{"tgw-rtb-propagation", "tgw-rtb-custom"}; !slices.Equal(got, want) {
		t.Fatalf("route tables = %v, want %v", got, want)
	}
	// A user can have created the default table, so the skip is not expected.
	checkSkips(t, skips,
		skipped(importreport.ReasonDeleted, transitGatewayRouteTableResourceType),
		skipped(importreport.ReasonOwnership, transitGatewayRouteTableResourceType),
		skipped(importreport.ReasonUnsupported, transitGatewayRouteTableResourceType))
	for _, diagnostic := range []string{"Skipping transit gateway route table tgw-rtb-default:", "Importing transit gateway route table tgw-rtb-propagation,"} {
		if !strings.Contains(output.String(), diagnostic) {
			t.Errorf("missing %q: %s", diagnostic, output)
		}
	}
}

func transitGatewayTestReader(t *testing.T, client discoveryHTTPClient) *ec2SDKReader {
	t.Helper()
	service := discoveryService(client)
	config, err := service.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	return (*ec2SDKReader)(ec2.NewFromConfig(config))
}

func TestTransitGatewayModifyingRequesterOwnsPeering(t *testing.T) {
	const account = "123456789012"
	svc := transitGatewayTestReader(t, func(r *http.Request) (*http.Response, error) {
		if action, _ := queryAction(t, r); action == "DescribeTransitGateways" {
			return discoveryXML(200, `<DescribeTransitGatewaysResponse><transitGatewaySet>
				<item><transitGatewayId>tgw-requester</transitGatewayId><ownerId>`+account+`</ownerId><state>modifying</state></item>
				<item><transitGatewayId>tgw-accepter</transitGatewayId><ownerId>`+account+`</ownerId><state>available</state></item>
				</transitGatewaySet></DescribeTransitGatewaysResponse>`)
		}
		return discoveryXML(200, `<DescribeTransitGatewayPeeringAttachmentsResponse><transitGatewayPeeringAttachments><item>
			<transitGatewayAttachmentId>tgw-attach-peer</transitGatewayAttachmentId><state>available</state>
			<requesterTgwInfo><transitGatewayId>tgw-requester</transitGatewayId></requesterTgwInfo>
			<accepterTgwInfo><transitGatewayId>tgw-accepter</transitGatewayId><region>us-east-1</region><ownerId>`+account+`</ownerId></accepterTgwInfo>
			</item></transitGatewayPeeringAttachments></DescribeTransitGatewayPeeringAttachmentsResponse>`)
	})
	var g TransitGatewayGenerator
	local, err := g.getTransitGateways(svc, account, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.getTransitGatewayPeeringAttachments(svc, local, true, true); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, resource := range g.Resources {
		got = append(got, resource.InstanceInfo.Type+"/"+resource.InstanceState.ID)
	}
	want := []string{"aws_ec2_transit_gateway/tgw-requester", "aws_ec2_transit_gateway/tgw-accepter", "aws_ec2_transit_gateway_peering_attachment/tgw-attach-peer"}
	if !slices.Equal(got, want) {
		t.Fatalf("resources = %v, want %v", got, want)
	}
}

func TestEC2NetworkDiscoveryRejectsRepeatedTokens(t *testing.T) {
	var tgw TransitGatewayGenerator
	for name, load := range map[string]func(*ec2SDKReader) error{
		"gateways":            func(svc *ec2SDKReader) error { _, err := tgw.getTransitGateways(svc, "", true); return err },
		"route tables":        func(svc *ec2SDKReader) error { return tgw.getTransitGatewayRouteTables(svc, nil, nil) },
		"VPC attachments":     func(svc *ec2SDKReader) error { return tgw.getTransitGatewayVpcAttachments(svc, "") },
		"peering attachments": func(svc *ec2SDKReader) error { return tgw.getTransitGatewayPeeringAttachments(svc, nil, true, true) },
		"associations": func(svc *ec2SDKReader) error {
			return tgw.getTransitGatewayRouteTableChildren(svc, types.TransitGatewayRouteTable{TransitGatewayRouteTableId: aws.String("table")})
		},
		"connects":            func(svc *ec2SDKReader) error { return tgw.getTransitGatewayConnects(svc) },
		"connect peers":       func(svc *ec2SDKReader) error { return tgw.getTransitGatewayConnectPeers(svc) },
		"multicast domains":   func(svc *ec2SDKReader) error { return tgw.getTransitGatewayMulticastDomains(svc) },
		"policy tables":       func(svc *ec2SDKReader) error { return tgw.getTransitGatewayPolicyTables(svc, nil, true, true) },
		"policy associations": func(svc *ec2SDKReader) error { return tgw.getTransitGatewayPolicyTableAssociations(svc, "table") },
		"propagations": func(svc *ec2SDKReader) error {
			return tgw.getTransitGatewayRouteTableChildren(svc, types.TransitGatewayRouteTable{TransitGatewayRouteTableId: aws.String("table"), DefaultAssociationRouteTable: aws.Bool(true)})
		},
		"prefix list references": func(svc *ec2SDKReader) error { return tgw.getTransitGatewayPrefixListReferences(svc, "table") },
		"static routes":          func(svc *ec2SDKReader) error { return tgw.getTransitGatewayStaticRoutes(svc, "table") },
		"metering policies":      func(svc *ec2SDKReader) error { return tgw.getTransitGatewayMeteringPolicies(svc, true, true) },
		"metering entries": func(svc *ec2SDKReader) error {
			_, err := listTransitGatewayMeteringPolicyEntries(svc, "policy")
			return err
		},
		"VPC route tables": func(svc *ec2SDKReader) error {
			_, err := (&RouteTableGenerator{}).createRouteTablesResources(svc, "")
			return err
		},
		"endpoint services": func(svc *ec2SDKReader) error { return (&VpcEndpointServiceGenerator{}).loadEndpointServices(svc) },
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			svc := transitGatewayTestReader(t, func(r *http.Request) (*http.Response, error) {
				if calls++; calls > 2 {
					t.Fatal("repeated a token")
				}
				action, _ := queryAction(t, r)
				return discoveryXML(200, "<"+action+"Response><nextToken>cycle</nextToken></"+action+"Response>")
			})
			if err := load(svc); err == nil || !strings.Contains(err.Error(), "repeated continuation token") {
				t.Fatalf("accepted a repeated token: %v", err)
			}
		})
	}
}

// A list can show an object on two pages while its state changes. An object
// that is imported is not left out, also if a filter names it.
func TestTransitGatewayChildrenThatBecomeReady(t *testing.T) {
	item := func(attachment, state string) string {
		return "<item><transitGatewayAttachmentId>" + attachment + "</transitGatewayAttachmentId><state>" + state + "</state></item>"
	}
	for _, tc := range []struct {
		kind, action, list string
		pages              [2]string
	}{
		{transitGatewayRouteTableAssociationResourceType, "GetTransitGatewayRouteTableAssociations", "associations",
			[2]string{item("moving", "associating") + item("steady", "associated") + item("new", "associating"), item("moving", "associated") + item("steady", "associating")}},
		{transitGatewayRouteTablePropagationResourceType, "GetTransitGatewayRouteTablePropagations", "transitGatewayRouteTablePropagations",
			[2]string{item("moving", "enabling") + item("steady", "enabled") + item("new", "enabling"), item("moving", "enabled") + item("steady", "enabling")}},
	} {
		svc := transitGatewayTestReader(t, func(r *http.Request) (*http.Response, error) {
			action, fields := queryAction(t, r)
			if action != tc.action {
				t.Errorf("unexpected %s", action)
			}
			page, next := tc.pages[0], "<nextToken>more</nextToken>"
			if fields.Get("NextToken") != "" {
				page, next = tc.pages[1], ""
			}
			return discoveryXML(200, "<"+action+"Response><"+tc.list+">"+page+"</"+tc.list+">"+next+"</"+action+"Response>")
		})
		g, skips := &TransitGatewayGenerator{}, &importreport.Skips{}
		g.CollectSkips(skips)
		g.SetProviderName("aws")
		if err := g.ParseFilters([]string{tc.kind + "=table_moving:table_steady:table_new"}); err != nil {
			t.Fatal(err)
		}
		if err := g.settleSkips(func() error {
			return g.getTransitGatewayRouteTableChildren(svc, types.TransitGatewayRouteTable{TransitGatewayRouteTableId: aws.String("table")})
		}); err != nil {
			t.Fatal(err)
		}
		if got := awsResourceIDs(g.Resources, tc.kind); !slices.Equal(got, []string{"table_moving", "table_steady"}) {
			t.Errorf("%s: found %v", tc.kind, got)
		}
		want := skipped(importreport.ReasonNotReady, tc.kind)
		want.Requested = true
		checkSkips(t, skips, want)
	}
}

func TestTransitGatewayPeeringAttachments(t *testing.T) {
	const accepter = "tgw-attach-selected"
	for _, filtered := range []bool{false, true} {
		var g TransitGatewayGenerator
		if filtered {
			if err := g.ParseFilters([]string{transitGatewayPeeringAttachmentAccepterType + "=" + accepter}); err != nil {
				t.Fatal(err)
			}
		}
		svc := transitGatewayTestReader(t, func(r *http.Request) (*http.Response, error) {
			_, fields := queryAction(t, r)
			if filtered && fields.Get("TransitGatewayAttachmentIds.1") != accepter {
				t.Fatalf("unscoped accepter lookup: %v", fields)
			}
			return discoveryXML(200, `<DescribeTransitGatewayPeeringAttachmentsResponse><transitGatewayPeeringAttachments><item>
				<transitGatewayAttachmentId>`+accepter+`</transitGatewayAttachmentId><state>available</state>
				<requesterTgwInfo><transitGatewayId>tgw-remote</transitGatewayId></requesterTgwInfo>
				<accepterTgwInfo><transitGatewayId>tgw-local</transitGatewayId><ownerId>123456789012</ownerId><region>us-east-1</region></accepterTgwInfo>
			</item></transitGatewayPeeringAttachments></DescribeTransitGatewayPeeringAttachmentsResponse>`)
		})
		if err := g.getTransitGatewayPeeringAttachments(svc, map[string]struct{}{"tgw-local": {}}, !filtered, true); err != nil {
			t.Fatal(err)
		}
		if filtered {
			if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != accepter || g.Resources[0].InstanceInfo.Type != transitGatewayPeeringAttachmentAccepterType {
				t.Fatalf("explicit accepter missing: %v", g.Resources)
			}
		} else if len(g.Resources) != 0 {
			t.Fatal("inferred acceptance from a local peer")
		}
	}
}

func TestTransitGatewayAddOnResourceIDs(t *testing.T) {
	if got, want := transitGatewayCompositeID("tgw-rtb-123", "pl-123"), "tgw-rtb-123_pl-123"; got != want {
		t.Fatalf("transitGatewayCompositeID() = %q, want %q", got, want)
	}
	if got, want := transitGatewayMeteringPolicyEntryID("tgw-mp-123", "100"), "tgw-mp-123,100"; got != want {
		t.Fatalf("transitGatewayMeteringPolicyEntryID() = %q, want %q", got, want)
	}
}

func TestTransitGatewayShouldLoadResourceForTypedFilters(t *testing.T) {
	g := TransitGatewayGenerator{}
	if !g.shouldLoadTransitGatewayResource(transitGatewayConnectResourceType) {
		t.Fatal("without typed filters, connect resources should load")
	}

	g.Filter = []terraformutils.ResourceFilter{{
		ServiceName:      transitGatewayResourceType,
		FieldPath:        "id",
		AcceptableValues: []string{"tgw-123"},
	}}
	if !g.shouldLoadTransitGatewayResource(transitGatewayResourceType) {
		t.Fatal("typed transit gateway filter should load transit gateways")
	}
	if g.shouldLoadTransitGatewayResource(transitGatewayConnectResourceType) {
		t.Fatal("typed transit gateway filter should skip connect discovery")
	}
	if g.shouldLoadTransitGatewayResource(transitGatewayMeteringPolicyResourceType, transitGatewayMeteringPolicyEntryResourceType) {
		t.Fatal("typed transit gateway filter should skip metering discovery")
	}

	g.Filter = []terraformutils.ResourceFilter{{
		ServiceName:      "aws_vpc",
		FieldPath:        "id",
		AcceptableValues: []string{"vpc-123"},
	}}
	if !g.shouldLoadTransitGatewayResource(transitGatewayResourceType) {
		t.Fatal("unrelated typed filter should preserve transit gateway discovery")
	}
	if !g.shouldLoadTransitGatewayResource(transitGatewayConnectResourceType) {
		t.Fatal("unrelated typed filter should preserve transit gateway add-on discovery")
	}
	if !g.shouldLoadTransitGatewayResource(transitGatewayPeeringAttachmentResourceType) {
		t.Fatal("unrelated typed filter should preserve peering discovery")
	}

	g.Filter = []terraformutils.ResourceFilter{{
		ServiceName:      "ec2_transit_gateway_connect",
		FieldPath:        "id",
		AcceptableValues: []string{"tgw-attach-connect"},
	}}
	if !g.shouldLoadTransitGatewayResource(transitGatewayConnectResourceType) {
		t.Fatal("typed connect filter should load connect discovery")
	}
	if g.shouldLoadTransitGatewayResource(transitGatewayMulticastDomainResourceType) {
		t.Fatal("typed connect filter should skip multicast discovery")
	}

	g.Filter = []terraformutils.ResourceFilter{{
		ServiceName:      transitGatewayPeeringAttachmentResourceType,
		FieldPath:        "id",
		AcceptableValues: []string{"tgw-attach-peer"},
	}}
	if g.shouldLoadTransitGatewayResource(transitGatewayResourceType) {
		t.Fatal("typed peering filter should not request transit gateway resources")
	}
	if !g.shouldLoadTransitGatewayResource(transitGatewayPeeringAttachmentResourceType) {
		t.Fatal("typed peering filter should load peering attachment discovery")
	}
	if g.shouldLoadTransitGatewayResource(transitGatewayPeeringAttachmentAccepterType) {
		t.Fatal("typed peering attachment filter should skip peering accepter resources")
	}

	g.Filter = []terraformutils.ResourceFilter{{
		ServiceName:      "transit_gateway",
		FieldPath:        "id",
		AcceptableValues: []string{"tgw-123"},
	}}
	if !g.shouldLoadTransitGatewayResource(transitGatewayResourceType) {
		t.Fatal("service-name transit gateway filter should load transit gateway resources")
	}
	if g.shouldLoadTransitGatewayResource(transitGatewayConnectResourceType) {
		t.Fatal("service-name transit gateway filter should skip connect discovery")
	}

	g.Filter = []terraformutils.ResourceFilter{{
		FieldPath:        "id",
		AcceptableValues: []string{"tgw-123"},
	}}
	if !g.shouldLoadTransitGatewayResource(transitGatewayConnectResourceType) {
		t.Fatal("untyped ID filters should preserve broad discovery")
	}
}

func TestTransitGatewayCanCollectLocalIDsWithoutAppendingResources(t *testing.T) {
	g := TransitGatewayGenerator{}
	localTGWs := map[string]struct{}{}
	const account = "123456789012"
	for _, gateway := range []types.TransitGateway{
		{TransitGatewayId: aws.String("tgw-foreign"), OwnerId: aws.String("210987654321"), State: types.TransitGatewayStateAvailable},
		{TransitGatewayId: aws.String("tgw-unknown"), State: types.TransitGatewayStateAvailable},
	} {
		g.addTransitGatewayResource(gateway, account, localTGWs, true)
	}
	if len(localTGWs) != 0 || len(g.Resources) != 0 {
		t.Fatal("foreign or ownerless gateways must not establish local peering ownership")
	}
	g.addTransitGatewayResource(types.TransitGateway{
		TransitGatewayId: aws.String("tgw-pending"), OwnerId: aws.String(account), State: types.TransitGatewayStatePending,
	}, account, localTGWs, true)
	if _, ok := localTGWs["tgw-pending"]; !ok || len(g.Resources) != 0 {
		t.Fatal("a pending gateway is owned but not importable")
	}
	g.addTransitGatewayResource(types.TransitGateway{
		TransitGatewayId: aws.String("tgw-123"),
		OwnerId:          aws.String(account),
		State:            types.TransitGatewayStateAvailable,
	}, account, localTGWs, false)

	if _, ok := localTGWs["tgw-123"]; !ok {
		t.Fatal("local TGW ID was not collected")
	}
	if len(g.Resources) != 0 {
		t.Fatalf("helper TGW was appended to resources, got %d resources", len(g.Resources))
	}

	g.addTransitGatewayResource(types.TransitGateway{
		TransitGatewayId: aws.String("tgw-456"),
		OwnerId:          aws.String(account),
		State:            types.TransitGatewayStateAvailable,
	}, account, localTGWs, true)
	if len(g.Resources) != 1 {
		t.Fatalf("transit gateway resources len = %d, want 1", len(g.Resources))
	}
	if got := g.Resources[0].InstanceState.ID; got != "tgw-456" {
		t.Fatalf("appended transit gateway ID = %q, want tgw-456", got)
	}
}

func TestNewTransitGatewayPeeringAttachmentResourceHonorsRequestedTypes(t *testing.T) {
	localTGWs := map[string]struct{}{
		"tgw-local": {},
	}

	requesterResource, ok := newTransitGatewayPeeringAttachmentResource(types.TransitGatewayPeeringAttachment{
		TransitGatewayAttachmentId: aws.String("tgw-attach-requester"),
		State:                      types.TransitGatewayAttachmentStateAvailable,
		RequesterTgwInfo:           &types.PeeringTgwInfo{TransitGatewayId: aws.String("tgw-local")},
		AccepterTgwInfo:            &types.PeeringTgwInfo{TransitGatewayId: aws.String("tgw-remote"), Region: aws.String("us-west-2"), OwnerId: aws.String("210987654321")},
	}, localTGWs, true, false)
	assertTransitGatewayResource(t, requesterResource, ok, transitGatewayPeeringAttachmentResourceType, "tgw-attach-requester", nil)

	if _, ok := newTransitGatewayPeeringAttachmentResource(types.TransitGatewayPeeringAttachment{
		TransitGatewayAttachmentId: aws.String("tgw-attach-requester"),
		State:                      types.TransitGatewayAttachmentStateAvailable,
		RequesterTgwInfo:           &types.PeeringTgwInfo{TransitGatewayId: aws.String("tgw-local")},
		AccepterTgwInfo:            &types.PeeringTgwInfo{TransitGatewayId: aws.String("tgw-remote"), Region: aws.String("us-west-2"), OwnerId: aws.String("210987654321")},
	}, localTGWs, false, true); ok {
		t.Fatal("requester-side peering attachment should not be emitted when only accepter resources are requested")
	}

	accepterResource, ok := newTransitGatewayPeeringAttachmentResource(types.TransitGatewayPeeringAttachment{
		TransitGatewayAttachmentId: aws.String("tgw-attach-accepter"),
		State:                      types.TransitGatewayAttachmentStateAvailable,
		RequesterTgwInfo:           &types.PeeringTgwInfo{TransitGatewayId: aws.String("tgw-remote")},
		AccepterTgwInfo:            &types.PeeringTgwInfo{TransitGatewayId: aws.String("tgw-local"), Region: aws.String("us-east-1"), OwnerId: aws.String("123456789012")},
	}, localTGWs, false, true)
	assertTransitGatewayResource(t, accepterResource, ok, transitGatewayPeeringAttachmentAccepterType, "tgw-attach-accepter", nil)

	if _, ok := newTransitGatewayPeeringAttachmentResource(types.TransitGatewayPeeringAttachment{
		TransitGatewayAttachmentId: aws.String("tgw-attach-accepter"),
		State:                      types.TransitGatewayAttachmentStateAvailable,
		RequesterTgwInfo:           &types.PeeringTgwInfo{TransitGatewayId: aws.String("tgw-remote")},
		AccepterTgwInfo:            &types.PeeringTgwInfo{TransitGatewayId: aws.String("tgw-local"), Region: aws.String("us-east-1"), OwnerId: aws.String("123456789012")},
	}, localTGWs, true, false); ok {
		t.Fatal("accepter-side peering attachment should not be emitted when only requester resources are requested")
	}
}

func TestNewTransitGatewayConnectResource(t *testing.T) {
	resource, ok := newTransitGatewayConnectResource(types.TransitGatewayConnect{
		State:                               types.TransitGatewayAttachmentStateAvailable,
		TransitGatewayAttachmentId:          aws.String("tgw-attach-connect"),
		TransitGatewayId:                    aws.String("tgw-123"),
		TransportTransitGatewayAttachmentId: aws.String("tgw-attach-vpc"),
	})
	assertTransitGatewayResource(t, resource, ok, transitGatewayConnectResourceType, "tgw-attach-connect", map[string]string{
		"transit_gateway_id":      "tgw-123",
		"transport_attachment_id": "tgw-attach-vpc",
	})

	if _, ok := newTransitGatewayConnectResource(types.TransitGatewayConnect{
		State:                      types.TransitGatewayAttachmentStateDeleted,
		TransitGatewayAttachmentId: aws.String("tgw-attach-deleted"),
	}); ok {
		t.Fatal("deleted connect attachment should be skipped")
	}
}

func TestNewTransitGatewayConnectPeerResource(t *testing.T) {
	resource, ok := newTransitGatewayConnectPeerResource(types.TransitGatewayConnectPeer{
		State:                       types.TransitGatewayConnectPeerStateAvailable,
		TransitGatewayAttachmentId:  aws.String("tgw-attach-connect"),
		TransitGatewayConnectPeerId: aws.String("tgw-connect-peer-123"),
	})
	assertTransitGatewayResource(t, resource, ok, transitGatewayConnectPeerResourceType, "tgw-connect-peer-123", map[string]string{
		"transit_gateway_attachment_id": "tgw-attach-connect",
	})

	if _, ok := newTransitGatewayConnectPeerResource(types.TransitGatewayConnectPeer{
		State:                       types.TransitGatewayConnectPeerStateDeleting,
		TransitGatewayConnectPeerId: aws.String("tgw-connect-peer-deleting"),
	}); ok {
		t.Fatal("deleting connect peer should be skipped")
	}
}

func TestNewTransitGatewayPolicyAndRouteResources(t *testing.T) {
	policyTable, ok := newTransitGatewayPolicyTableResource(types.TransitGatewayPolicyTable{
		State:                       types.TransitGatewayPolicyTableStateAvailable,
		TransitGatewayId:            aws.String("tgw-123"),
		TransitGatewayPolicyTableId: aws.String("tgw-ptb-123"),
	})
	assertTransitGatewayResource(t, policyTable, ok, transitGatewayPolicyTableResourceType, "tgw-ptb-123", map[string]string{
		"transit_gateway_id": "tgw-123",
	})

	association, ok := newTransitGatewayPolicyTableAssociationResource(types.TransitGatewayPolicyTableAssociation{
		ResourceId:                  aws.String("vpc-123"),
		ResourceType:                types.TransitGatewayAttachmentResourceTypeVpc,
		State:                       types.TransitGatewayAssociationStateAssociated,
		TransitGatewayAttachmentId:  aws.String("tgw-attach-123"),
		TransitGatewayPolicyTableId: aws.String("tgw-ptb-123"),
	})
	assertTransitGatewayResource(t, association, ok, transitGatewayPolicyTableAssociationType, "tgw-ptb-123_tgw-attach-123", map[string]string{
		"resource_id":                     "vpc-123",
		"resource_type":                   "vpc",
		"transit_gateway_attachment_id":   "tgw-attach-123",
		"transit_gateway_policy_table_id": "tgw-ptb-123",
	})

	route, ok := newTransitGatewayRouteResource("tgw-rtb-123", types.TransitGatewayRoute{
		DestinationCidrBlock: aws.String("10.0.0.0/16"),
		State:                types.TransitGatewayRouteStateActive,
		Type:                 types.TransitGatewayRouteTypeStatic,
		TransitGatewayAttachments: []types.TransitGatewayRouteAttachment{
			{TransitGatewayAttachmentId: aws.String("tgw-attach-123")},
		},
	})
	assertTransitGatewayResource(t, route, ok, transitGatewayRouteResourceType, "tgw-rtb-123_10.0.0.0/16", map[string]string{
		"destination_cidr_block":         "10.0.0.0/16",
		"transit_gateway_attachment_id":  "tgw-attach-123",
		"transit_gateway_route_table_id": "tgw-rtb-123",
	})

	if _, ok := newTransitGatewayRouteResource("tgw-rtb-123", types.TransitGatewayRoute{
		DestinationCidrBlock: aws.String("10.0.0.0/16"),
		State:                types.TransitGatewayRouteStateActive,
		Type:                 types.TransitGatewayRouteTypePropagated,
	}); ok {
		t.Fatal("propagated route should be skipped to avoid duplicate ownership with route table propagation")
	}
}

func TestNewTransitGatewayMulticastAndPrefixListResources(t *testing.T) {
	multicast, ok := newTransitGatewayMulticastDomainResource(types.TransitGatewayMulticastDomain{
		State:                           types.TransitGatewayMulticastDomainStateAvailable,
		TransitGatewayId:                aws.String("tgw-123"),
		TransitGatewayMulticastDomainId: aws.String("tgw-mcast-domain-123"),
	})
	assertTransitGatewayResource(t, multicast, ok, transitGatewayMulticastDomainResourceType, "tgw-mcast-domain-123", map[string]string{
		"transit_gateway_id": "tgw-123",
	})

	reference, ok := newTransitGatewayPrefixListReferenceResource(types.TransitGatewayPrefixListReference{
		PrefixListId:               aws.String("pl-123"),
		PrefixListOwnerId:          aws.String("123456789012"),
		State:                      types.TransitGatewayPrefixListReferenceStateAvailable,
		TransitGatewayRouteTableId: aws.String("tgw-rtb-123"),
		TransitGatewayAttachment: &types.TransitGatewayPrefixListAttachment{
			TransitGatewayAttachmentId: aws.String("tgw-attach-123"),
		},
	})
	assertTransitGatewayResource(t, reference, ok, transitGatewayPrefixListReferenceResourceType, "tgw-rtb-123_pl-123", map[string]string{
		"prefix_list_id":                 "pl-123",
		"prefix_list_owner_id":           "123456789012",
		"transit_gateway_attachment_id":  "tgw-attach-123",
		"transit_gateway_route_table_id": "tgw-rtb-123",
	})
}

func TestNewTransitGatewayMeteringResources(t *testing.T) {
	policy, ok := newTransitGatewayMeteringPolicyResource(types.TransitGatewayMeteringPolicy{
		MiddleboxAttachmentIds:         []string{"tgw-attach-mbox-1", "tgw-attach-mbox-2"},
		State:                          types.TransitGatewayMeteringPolicyStateAvailable,
		TransitGatewayId:               aws.String("tgw-123"),
		TransitGatewayMeteringPolicyId: aws.String("tgw-mp-123"),
	})
	assertTransitGatewayResource(t, policy, ok, transitGatewayMeteringPolicyResourceType, "tgw-mp-123", map[string]string{
		"middlebox_attachment_ids.#":         "2",
		"middlebox_attachment_ids.0":         "tgw-attach-mbox-1",
		"middlebox_attachment_ids.1":         "tgw-attach-mbox-2",
		"transit_gateway_id":                 "tgw-123",
		"transit_gateway_metering_policy_id": "tgw-mp-123",
	})
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, policy)

	entry, ok := newTransitGatewayMeteringPolicyEntryResource("tgw-mp-123", types.TransitGatewayMeteringPolicyEntry{
		MeteredAccount:   types.TransitGatewayMeteringPayerTypeDestinationAttachmentOwner,
		PolicyRuleNumber: aws.String("100"),
		State:            types.TransitGatewayMeteringPolicyEntryStateAvailable,
		MeteringPolicyRule: &types.TransitGatewayMeteringPolicyRule{
			DestinationCidrBlock:                    aws.String("10.0.0.0/16"),
			DestinationPortRange:                    aws.String("443-443"),
			DestinationTransitGatewayAttachmentId:   aws.String("tgw-attach-dst"),
			DestinationTransitGatewayAttachmentType: types.TransitGatewayAttachmentResourceTypeVpc,
			Protocol:                                aws.String("6"),
			SourceCidrBlock:                         aws.String("10.1.0.0/16"),
			SourcePortRange:                         aws.String("1024-65535"),
			SourceTransitGatewayAttachmentId:        aws.String("tgw-attach-src"),
			SourceTransitGatewayAttachmentType:      types.TransitGatewayAttachmentResourceTypeConnect,
		},
	})
	assertTransitGatewayResource(t, entry, ok, transitGatewayMeteringPolicyEntryResourceType, "tgw-mp-123,100", map[string]string{
		"destination_cidr_block":                      "10.0.0.0/16",
		"destination_port_range":                      "443-443",
		"destination_transit_gateway_attachment_id":   "tgw-attach-dst",
		"destination_transit_gateway_attachment_type": "vpc",
		"metered_account":                             "destination-attachment-owner",
		"policy_rule_number":                          "100",
		"protocol":                                    "6",
		"source_cidr_block":                           "10.1.0.0/16",
		"source_port_range":                           "1024-65535",
		"source_transit_gateway_attachment_id":        "tgw-attach-src",
		"source_transit_gateway_attachment_type":      "connect",
		"transit_gateway_metering_policy_id":          "tgw-mp-123",
	})
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, entry)

	ownerEntry, ok := newTransitGatewayMeteringPolicyEntryResource("tgw-mp-123", types.TransitGatewayMeteringPolicyEntry{
		MeteredAccount:   types.TransitGatewayMeteringPayerTypeTransitGatewayOwner,
		PolicyRuleNumber: aws.String("200"),
		State:            types.TransitGatewayMeteringPolicyEntryStateAvailable,
	})
	assertTransitGatewayResource(t, ownerEntry, ok, transitGatewayMeteringPolicyEntryResourceType, "tgw-mp-123,200", map[string]string{
		"metered_account":                    "transit-gateway-owner",
		"policy_rule_number":                 "200",
		"transit_gateway_metering_policy_id": "tgw-mp-123",
	})
	assertAwsFrameworkResourcePreserveIDAfterRefresh(t, ownerEntry)

	if _, ok := newTransitGatewayMeteringPolicyResource(types.TransitGatewayMeteringPolicy{State: types.TransitGatewayMeteringPolicyStateDeleted, TransitGatewayId: aws.String("tgw-123"), TransitGatewayMeteringPolicyId: aws.String("tgw-mp-deleted")}); ok {
		t.Fatal("deleted metering policy should be skipped")
	}
	if _, ok := newTransitGatewayMeteringPolicyEntryResource("tgw-mp-123", types.TransitGatewayMeteringPolicyEntry{MeteredAccount: types.TransitGatewayMeteringPayerTypeTransitGatewayOwner, PolicyRuleNumber: aws.String("bad"), State: types.TransitGatewayMeteringPolicyEntryStateAvailable}); ok {
		t.Fatal("metering policy entry with nonnumeric rule number should be skipped")
	}
	if _, ok := newTransitGatewayMeteringPolicyEntryResource("tgw-mp-123", types.TransitGatewayMeteringPolicyEntry{MeteredAccount: types.TransitGatewayMeteringPayerType("unsupported-payer"), PolicyRuleNumber: aws.String("200"), State: types.TransitGatewayMeteringPolicyEntryStateAvailable}); ok {
		t.Fatal("metering policy entry with unsupported payer type should be skipped")
	}
	if _, ok := newTransitGatewayMeteringPolicyEntryResource("tgw-mp-123", types.TransitGatewayMeteringPolicyEntry{MeteredAccount: types.TransitGatewayMeteringPayerTypeTransitGatewayOwner, PolicyRuleNumber: aws.String("200"), State: types.TransitGatewayMeteringPolicyEntryStateDeleted}); ok {
		t.Fatal("deleted metering policy entry should be skipped")
	}
}

func TestTransitGatewayConnectPagination(t *testing.T) {
	client := &fakeTransitGatewayConnectsClient{
		pages: []*ec2.DescribeTransitGatewayConnectsOutput{
			{
				NextToken: aws.String("next"),
				TransitGatewayConnects: []types.TransitGatewayConnect{
					{
						State:                      types.TransitGatewayAttachmentStateAvailable,
						TransitGatewayAttachmentId: aws.String("tgw-attach-1"),
					},
				},
			},
			{
				TransitGatewayConnects: []types.TransitGatewayConnect{
					{
						State:                      types.TransitGatewayAttachmentStateAvailable,
						TransitGatewayAttachmentId: aws.String("tgw-attach-2"),
					},
				},
			},
		},
	}
	g := TransitGatewayGenerator{}
	if err := g.getTransitGatewayConnects(client); err != nil {
		t.Fatalf("getTransitGatewayConnects() error = %v", err)
	}
	if client.calls != 2 {
		t.Fatalf("DescribeTransitGatewayConnects calls = %d, want 2", client.calls)
	}
	if len(g.Resources) != 2 {
		t.Fatalf("resources = %d, want 2", len(g.Resources))
	}
}

func TestTransitGatewayMeteringPolicyPagination(t *testing.T) {
	client := &fakeTransitGatewayMeteringPolicyClient{
		policyPages: []*ec2.DescribeTransitGatewayMeteringPoliciesOutput{
			{
				NextToken: aws.String("next-policy"),
				TransitGatewayMeteringPolicies: []types.TransitGatewayMeteringPolicy{
					{
						State:                          types.TransitGatewayMeteringPolicyStateAvailable,
						TransitGatewayId:               aws.String("tgw-123"),
						TransitGatewayMeteringPolicyId: aws.String("tgw-mp-1"),
					},
				},
			},
			{
				NextToken: aws.String(""),
				TransitGatewayMeteringPolicies: []types.TransitGatewayMeteringPolicy{
					{
						State:                          types.TransitGatewayMeteringPolicyStateDeleted,
						TransitGatewayId:               aws.String("tgw-123"),
						TransitGatewayMeteringPolicyId: aws.String("tgw-mp-deleted"),
					},
				},
			},
		},
		entryPagesByPolicy: map[string][]*ec2.GetTransitGatewayMeteringPolicyEntriesOutput{
			"tgw-mp-1": {
				{
					NextToken: aws.String("next-entry"),
					TransitGatewayMeteringPolicyEntries: []types.TransitGatewayMeteringPolicyEntry{
						{
							MeteredAccount:   types.TransitGatewayMeteringPayerTypeSourceAttachmentOwner,
							PolicyRuleNumber: aws.String("100"),
							State:            types.TransitGatewayMeteringPolicyEntryStateAvailable,
						},
					},
				},
				{
					NextToken: aws.String(""),
					TransitGatewayMeteringPolicyEntries: []types.TransitGatewayMeteringPolicyEntry{
						{
							MeteredAccount:   types.TransitGatewayMeteringPayerTypeTransitGatewayOwner,
							PolicyRuleNumber: aws.String("200"),
							State:            types.TransitGatewayMeteringPolicyEntryStateAvailable,
						},
					},
				},
			},
		},
	}
	g := TransitGatewayGenerator{}
	if err := g.getTransitGatewayMeteringPolicies(client, true, true); err != nil {
		t.Fatalf("getTransitGatewayMeteringPolicies() error = %v", err)
	}
	if client.policyCalls != 2 {
		t.Fatalf("DescribeTransitGatewayMeteringPolicies calls = %d, want 2", client.policyCalls)
	}
	if got, want := StringValue(client.policyInputs[1].NextToken), "next-policy"; got != want {
		t.Fatalf("policy next token = %q, want %q", got, want)
	}
	if client.entryCalls != 2 {
		t.Fatalf("GetTransitGatewayMeteringPolicyEntries calls = %d, want 2", client.entryCalls)
	}
	if got, want := StringValue(client.entryInputs[1].NextToken), "next-entry"; got != want {
		t.Fatalf("entry next token = %q, want %q", got, want)
	}
	if len(g.Resources) != 3 {
		t.Fatalf("resources = %d, want 3", len(g.Resources))
	}
}

func TestTransitGatewayMeteringPolicySkipsEntriesWhenFilteredOut(t *testing.T) {
	client := &fakeTransitGatewayMeteringPolicyClient{
		policyPages: []*ec2.DescribeTransitGatewayMeteringPoliciesOutput{
			{
				TransitGatewayMeteringPolicies: []types.TransitGatewayMeteringPolicy{
					{
						State:                          types.TransitGatewayMeteringPolicyStateAvailable,
						TransitGatewayId:               aws.String("tgw-123"),
						TransitGatewayMeteringPolicyId: aws.String("tgw-mp-1"),
					},
				},
			},
		},
	}
	g := TransitGatewayGenerator{}
	if err := g.getTransitGatewayMeteringPolicies(client, true, false); err != nil {
		t.Fatalf("getTransitGatewayMeteringPolicies() error = %v", err)
	}
	if client.entryCalls != 0 {
		t.Fatalf("GetTransitGatewayMeteringPolicyEntries calls = %d, want 0", client.entryCalls)
	}
	if len(g.Resources) != 1 {
		t.Fatalf("resources = %d, want 1", len(g.Resources))
	}
}

func TestTransitGatewayMeteringPaginationStopsOnEmptyTokens(t *testing.T) {
	client := &fakeTransitGatewayMeteringPolicyClient{
		policyPages: []*ec2.DescribeTransitGatewayMeteringPoliciesOutput{
			{
				NextToken: aws.String(""),
				TransitGatewayMeteringPolicies: []types.TransitGatewayMeteringPolicy{
					{
						State:                          types.TransitGatewayMeteringPolicyStateAvailable,
						TransitGatewayId:               aws.String("tgw-123"),
						TransitGatewayMeteringPolicyId: aws.String("tgw-mp-empty-token"),
					},
				},
			},
		},
		entryPagesByPolicy: map[string][]*ec2.GetTransitGatewayMeteringPolicyEntriesOutput{
			"tgw-mp-empty-token": {
				{
					NextToken: aws.String(""),
					TransitGatewayMeteringPolicyEntries: []types.TransitGatewayMeteringPolicyEntry{
						{
							MeteredAccount:   types.TransitGatewayMeteringPayerTypeSourceAttachmentOwner,
							PolicyRuleNumber: aws.String("100"),
							State:            types.TransitGatewayMeteringPolicyEntryStateAvailable,
						},
					},
				},
			},
		},
	}
	g := TransitGatewayGenerator{}
	if err := g.getTransitGatewayMeteringPolicies(client, true, true); err != nil {
		t.Fatalf("getTransitGatewayMeteringPolicies() error = %v", err)
	}
	if client.policyCalls != 1 {
		t.Fatalf("DescribeTransitGatewayMeteringPolicies calls = %d, want 1", client.policyCalls)
	}
	if client.entryCalls != 1 {
		t.Fatalf("GetTransitGatewayMeteringPolicyEntries calls = %d, want 1", client.entryCalls)
	}
	if len(g.Resources) != 2 {
		t.Fatalf("resources = %d, want 2", len(g.Resources))
	}
}

func TestTransitGatewayStaticRoutePaginationFiltersAndSkips(t *testing.T) {
	client := &fakeTransitGatewayRoutesClient{
		pages: []*ec2.SearchTransitGatewayRoutesOutput{
			{
				NextToken: aws.String("next"),
				Routes: []types.TransitGatewayRoute{
					{
						DestinationCidrBlock: aws.String("10.0.0.0/16"),
						State:                types.TransitGatewayRouteStateActive,
						Type:                 types.TransitGatewayRouteTypeStatic,
					},
				},
			},
			{
				Routes: []types.TransitGatewayRoute{
					{
						DestinationCidrBlock: aws.String("10.1.0.0/16"),
						State:                types.TransitGatewayRouteStateActive,
						Type:                 types.TransitGatewayRouteTypePropagated,
					},
				},
			},
		},
	}
	g := TransitGatewayGenerator{}
	if err := g.getTransitGatewayStaticRoutes(client, "tgw-rtb-123"); err != nil {
		t.Fatalf("getTransitGatewayStaticRoutes() error = %v", err)
	}
	if client.calls != 2 {
		t.Fatalf("SearchTransitGatewayRoutes calls = %d, want 2", client.calls)
	}
	if len(client.filters) != 2 {
		t.Fatalf("filters = %d, want 2", len(client.filters))
	}
	if len(g.Resources) != 1 {
		t.Fatalf("resources = %d, want 1", len(g.Resources))
	}
}

type fakeTransitGatewayMeteringPolicyClient struct {
	policyPages        []*ec2.DescribeTransitGatewayMeteringPoliciesOutput
	policyInputs       []*ec2.DescribeTransitGatewayMeteringPoliciesInput
	policyCalls        int
	entryPagesByPolicy map[string][]*ec2.GetTransitGatewayMeteringPolicyEntriesOutput
	entryInputs        []*ec2.GetTransitGatewayMeteringPolicyEntriesInput
	entryCalls         int
}

func (c *fakeTransitGatewayMeteringPolicyClient) DescribeTransitGatewayMeteringPolicies(_ context.Context, input *ec2.DescribeTransitGatewayMeteringPoliciesInput, _ ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayMeteringPoliciesOutput, error) {
	c.policyInputs = append(c.policyInputs, input)
	page := c.policyPages[c.policyCalls]
	c.policyCalls++
	return page, nil
}

func (c *fakeTransitGatewayMeteringPolicyClient) GetTransitGatewayMeteringPolicyEntries(_ context.Context, input *ec2.GetTransitGatewayMeteringPolicyEntriesInput, _ ...func(*ec2.Options)) (*ec2.GetTransitGatewayMeteringPolicyEntriesOutput, error) {
	c.entryInputs = append(c.entryInputs, input)
	policyID := StringValue(input.TransitGatewayMeteringPolicyId)
	pages := c.entryPagesByPolicy[policyID]
	page := pages[0]
	c.entryPagesByPolicy[policyID] = pages[1:]
	c.entryCalls++
	return page, nil
}

type fakeTransitGatewayConnectsClient struct {
	pages []*ec2.DescribeTransitGatewayConnectsOutput
	calls int
}

func (c *fakeTransitGatewayConnectsClient) DescribeTransitGatewayConnects(context.Context, *ec2.DescribeTransitGatewayConnectsInput, ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayConnectsOutput, error) {
	page := c.pages[c.calls]
	c.calls++
	return page, nil
}

type fakeTransitGatewayRoutesClient struct {
	pages   []*ec2.SearchTransitGatewayRoutesOutput
	calls   int
	filters []types.Filter
}

func (c *fakeTransitGatewayRoutesClient) SearchTransitGatewayRoutes(_ context.Context, input *ec2.SearchTransitGatewayRoutesInput, _ ...func(*ec2.Options)) (*ec2.SearchTransitGatewayRoutesOutput, error) {
	if c.calls == 0 {
		c.filters = input.Filters
	}
	page := c.pages[c.calls]
	c.calls++
	return page, nil
}

func assertTransitGatewayResource(t *testing.T, resource terraformutils.Resource, ok bool, resourceType, id string, attributes map[string]string) {
	t.Helper()
	if !ok {
		t.Fatalf("expected %s resource", resourceType)
	}
	if resource.InstanceInfo.Type != resourceType {
		t.Fatalf("resource type = %q, want %s", resource.InstanceInfo.Type, resourceType)
	}
	if resource.InstanceState.ID != id {
		t.Fatalf("resource ID = %q, want %s", resource.InstanceState.ID, id)
	}
	for key, want := range attributes {
		if got := resource.InstanceState.Attributes[key]; got != want {
			t.Fatalf("attribute %s = %q, want %q", key, got, want)
		}
	}
}
