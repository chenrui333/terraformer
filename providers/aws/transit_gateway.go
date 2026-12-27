// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var tgwAllowEmptyValues = []string{"tags."}

const (
	transitGatewayResourceType                      = "aws_ec2_transit_gateway"
	transitGatewayConnectResourceType               = "aws_ec2_transit_gateway_connect"
	transitGatewayConnectPeerResourceType           = "aws_ec2_transit_gateway_connect_peer"
	transitGatewayMeteringPolicyResourceType        = "aws_ec2_transit_gateway_metering_policy"
	transitGatewayMeteringPolicyEntryResourceType   = "aws_ec2_transit_gateway_metering_policy_entry"
	transitGatewayMulticastDomainResourceType       = "aws_ec2_transit_gateway_multicast_domain"
	transitGatewayPeeringAttachmentResourceType     = "aws_ec2_transit_gateway_peering_attachment"
	transitGatewayPeeringAttachmentAccepterType     = "aws_ec2_transit_gateway_peering_attachment_accepter"
	transitGatewayPolicyTableResourceType           = "aws_ec2_transit_gateway_policy_table"
	transitGatewayPolicyTableAssociationType        = "aws_ec2_transit_gateway_policy_table_association"
	transitGatewayPrefixListReferenceResourceType   = "aws_ec2_transit_gateway_prefix_list_reference"
	transitGatewayRouteResourceType                 = "aws_ec2_transit_gateway_route"
	transitGatewayRouteTableResourceType            = "aws_ec2_transit_gateway_route_table"
	transitGatewayRouteTableAssociationResourceType = "aws_ec2_transit_gateway_route_table_association"
	transitGatewayRouteTablePropagationResourceType = "aws_ec2_transit_gateway_route_table_propagation"
	transitGatewayVpcAttachmentResourceType         = "aws_ec2_transit_gateway_vpc_attachment"
	transitGatewayResourceIDSeparator               = "_"
	transitGatewayMeteringPolicyEntryIDSeparator    = ","
)

type TransitGatewayGenerator struct {
	AWSService
}

type transitGatewayMeteringPolicyAPIClient interface {
	DescribeTransitGatewayMeteringPolicies(context.Context, *ec2.DescribeTransitGatewayMeteringPoliciesInput, ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayMeteringPoliciesOutput, error)
	GetTransitGatewayMeteringPolicyEntries(context.Context, *ec2.GetTransitGatewayMeteringPolicyEntriesInput, ...func(*ec2.Options)) (*ec2.GetTransitGatewayMeteringPolicyEntriesOutput, error)
}

func (g *TransitGatewayGenerator) addTransitGatewayResource(tgw types.TransitGateway, accountID string, localTGWs map[string]struct{}, addResource bool) {
	transitGatewayID := StringValue(tgw.TransitGatewayId)
	if transitGatewayID == "" || StringValue(tgw.OwnerId) != accountID {
		return
	}
	// Ownership decides which side of a peering we manage, whatever the state.
	localTGWs[transitGatewayID] = struct{}{}
	g.countUnready(!addResource || tgw.State == types.TransitGatewayStateAvailable || tgw.State == types.TransitGatewayStateModifying, "aws_ec2_transit_gateway", transitGatewayID, awsStateReason(string(tgw.State)))
	if !addResource || (tgw.State != types.TransitGatewayStateAvailable && tgw.State != types.TransitGatewayStateModifying) {
		return
	}
	g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
		transitGatewayID,
		transitGatewayID,
		transitGatewayResourceType,
		"aws",
		tgwAllowEmptyValues,
	))
}

func (g *TransitGatewayGenerator) getTransitGateways(svc *ec2SDKReader, accountID string, addResources bool) (map[string]struct{}, error) {
	localTGWs := make(map[string]struct{})
	seen := awsPageTokens{}
	p := ec2.NewDescribeTransitGatewaysPaginator(svc, &ec2.DescribeTransitGatewaysInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		if err := seen.check("DescribeTransitGateways", page.NextToken, false); err != nil {
			return nil, err
		}
		for _, tgw := range page.TransitGateways {
			g.addTransitGatewayResource(tgw, accountID, localTGWs, addResources)
		}
	}
	return localTGWs, nil
}

func (g *TransitGatewayGenerator) getTransitGatewayRouteTables(svc ec2.DescribeTransitGatewayRouteTablesAPIClient, local map[string]struct{}, loadChildren func(types.TransitGatewayRouteTable) error) error {
	seen := awsPageTokens{}
	p := ec2.NewDescribeTransitGatewayRouteTablesPaginator(svc, &ec2.DescribeTransitGatewayRouteTablesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeTransitGatewayRouteTables", page.NextToken, false); err != nil {
			return err
		}
		for _, tgwrt := range page.TransitGatewayRouteTables {
			id := StringValue(tgwrt.TransitGatewayRouteTableId)
			if id == "" {
				continue
			}
			if _, owned := local[StringValue(tgwrt.TransitGatewayId)]; !owned {
				if g.shouldLoadTransitGatewayResource(transitGatewayRouteTableResourceType) {
					g.countForeign(transitGatewayRouteTableResourceType, id)
				}
				continue
			}
			if tgwrt.State != types.TransitGatewayRouteTableStateAvailable {
				g.countUnready(!g.shouldLoadTransitGatewayResource(transitGatewayRouteTableResourceType), transitGatewayRouteTableResourceType, id, awsStateReason(string(tgwrt.State)))
				continue
			}
			if loadChildren != nil {
				if err := loadChildren(tgwrt); err != nil {
					return err
				}
			}
			if !g.shouldLoadTransitGatewayResource(transitGatewayRouteTableResourceType) {
				continue
			}
			// EC2 doesn't say whether AWS or a user created a default table.
			// Its explicit routes are imported either way, so never omit a
			// table without saying that they refer to it by a literal ID.
			if aws.ToBool(tgwrt.DefaultAssociationRouteTable) {
				log.Printf("Skipping transit gateway route table %s: it is the default association table of %s. Its static routes and prefix list references keep the literal table ID", id, StringValue(tgwrt.TransitGatewayId))
				g.CountSkipped(importreport.ReasonUnsupported, transitGatewayRouteTableResourceType, id)
				continue
			}
			if aws.ToBool(tgwrt.DefaultPropagationRouteTable) {
				log.Printf("Importing transit gateway route table %s, the default propagation table of %s. If AWS created it with the gateway, remove it from the generated configuration and state", id, StringValue(tgwrt.TransitGatewayId))
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				transitGatewayRouteTableResourceType,
				"aws",
				tgwAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayVpcAttachments(svc *ec2SDKReader, accountID string) error {
	seen := awsPageTokens{}
	p := ec2.NewDescribeTransitGatewayVpcAttachmentsPaginator(svc, &ec2.DescribeTransitGatewayVpcAttachmentsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeTransitGatewayVpcAttachments", page.NextToken, false); err != nil {
			return err
		}
		for _, tgwa := range page.TransitGatewayVpcAttachments {
			// A RAM participant can own the VPC attachment without owning the
			// gateway; the gateway owner sees the same attachment as an accepter.
			g.countUnready(StringValue(tgwa.VpcOwnerId) != accountID || tgwa.State == types.TransitGatewayAttachmentStateAvailable, "aws_ec2_transit_gateway_vpc_attachment", StringValue(tgwa.TransitGatewayAttachmentId), awsStateReason(string(tgwa.State)))
			if tgwa.State != types.TransitGatewayAttachmentStateAvailable ||
				StringValue(tgwa.VpcOwnerId) != accountID || StringValue(tgwa.TransitGatewayAttachmentId) == "" {
				if StringValue(tgwa.VpcOwnerId) != accountID {
					g.countForeign(transitGatewayVpcAttachmentResourceType, StringValue(tgwa.TransitGatewayAttachmentId))
				}
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				StringValue(tgwa.TransitGatewayAttachmentId),
				StringValue(tgwa.TransitGatewayAttachmentId),
				transitGatewayVpcAttachmentResourceType,
				"aws",
				tgwAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayPeeringAttachments(svc *ec2SDKReader, localTGWs map[string]struct{}, loadAttachments, loadAccepters bool) error {
	seen := awsPageTokens{}
	requested := awsTypedIDFilterValues(g.Filter, transitGatewayPeeringAttachmentResourceType)
	accepters := awsTypedIDFilterValues(g.Filter, transitGatewayPeeringAttachmentAccepterType)
	input := &ec2.DescribeTransitGatewayPeeringAttachmentsInput{}
	if !loadAttachments || len(requested) != 0 {
		input.TransitGatewayAttachmentIds = slices.Sorted(maps.Keys(awsMergeIDFilterValues(requested, accepters)))
	}
	p := ec2.NewDescribeTransitGatewayPeeringAttachmentsPaginator(svc, input)
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeTransitGatewayPeeringAttachments", page.NextToken, false); err != nil {
			return err
		}
		for _, att := range page.TransitGatewayPeeringAttachments {
			id := StringValue(att.TransitGatewayAttachmentId)
			resource, ok := newTransitGatewayPeeringAttachmentResource(att, localTGWs,
				loadAttachments && awsIDFilterAllows(requested, id), loadAccepters && accepters[id])
			if !ok {
				if att.State != types.TransitGatewayAttachmentStateAvailable && att.RequesterTgwInfo != nil {
					_, local := localTGWs[StringValue(att.RequesterTgwInfo.TransitGatewayId)]
					g.countUnready(!local || !loadAttachments, transitGatewayPeeringAttachmentResourceType, id, awsStateReason(string(att.State)))
					g.countUnready(local || !loadAccepters || !accepters[id], transitGatewayPeeringAttachmentAccepterType, id, awsStateReason(string(att.State)))
				}
				continue
			}
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

func newTransitGatewayPeeringAttachmentResource(att types.TransitGatewayPeeringAttachment, localTGWs map[string]struct{}, loadAttachments, loadAccepters bool) (terraformutils.Resource, bool) {
	if att.State != types.TransitGatewayAttachmentStateAvailable || att.RequesterTgwInfo == nil || att.AccepterTgwInfo == nil {
		return terraformutils.Resource{}, false
	}
	attachmentID := StringValue(att.TransitGatewayAttachmentId)
	if attachmentID == "" {
		return terraformutils.Resource{}, false
	}

	requesterTGW := StringValue(att.RequesterTgwInfo.TransitGatewayId)
	accepterTGW := StringValue(att.AccepterTgwInfo.TransitGatewayId)
	// Cloud WAN peerings can have a core network instead of a peer gateway.
	if requesterTGW == "" || accepterTGW == "" || StringValue(att.AccepterTgwInfo.Region) == "" || StringValue(att.AccepterTgwInfo.OwnerId) == "" {
		return terraformutils.Resource{}, false
	}

	resourceType := ""
	if _, isLocal := localTGWs[requesterTGW]; isLocal && loadAttachments {
		resourceType = transitGatewayPeeringAttachmentResourceType
	} else if _, isLocal := localTGWs[accepterTGW]; isLocal && loadAccepters {
		resourceType = transitGatewayPeeringAttachmentAccepterType
	} else {
		return terraformutils.Resource{}, false
	}

	return terraformutils.NewSimpleResource(
		attachmentID,
		attachmentID,
		resourceType,
		"aws",
		tgwAllowEmptyValues,
	), true
}

func (g *TransitGatewayGenerator) selectsRoutingChild(kind, tableID string) bool {
	return g.shouldLoadTransitGatewayResource(kind) && awsIDFiltersMatch(g.Filter, strings.TrimPrefix(kind, "aws_"), func(id string) bool {
		return strings.HasPrefix(id, tableID+transitGatewayResourceIDSeparator)
	})
}

func (g *TransitGatewayGenerator) getTransitGatewayRouteTableChildren(svc *ec2SDKReader, rt types.TransitGatewayRouteTable) error {
	tableID := StringValue(rt.TransitGatewayRouteTableId)
	isDefaultAssociation := rt.DefaultAssociationRouteTable != nil && *rt.DefaultAssociationRouteTable
	isDefaultPropagation := rt.DefaultPropagationRouteTable != nil && *rt.DefaultPropagationRouteTable

	if !isDefaultAssociation && g.selectsRoutingChild(transitGatewayRouteTableAssociationResourceType, tableID) {
		tokens := awsPageTokens{}
		assocPages := ec2.NewGetTransitGatewayRouteTableAssociationsPaginator(svc, &ec2.GetTransitGatewayRouteTableAssociationsInput{
			TransitGatewayRouteTableId: rt.TransitGatewayRouteTableId,
		})
		for assocPages.HasMorePages() {
			assocPage, err := assocPages.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := tokens.check("GetTransitGatewayRouteTableAssociations", assocPage.NextToken, false); err != nil {
				return err
			}
			for _, assoc := range assocPage.Associations {
				g.countUnready(assoc.State == types.TransitGatewayAssociationStateAssociated || StringValue(assoc.TransitGatewayAttachmentId) == "", "aws_ec2_transit_gateway_route_table_association", tableID+"_"+StringValue(assoc.TransitGatewayAttachmentId), awsStateReason(string(assoc.State)))
				if assoc.State != types.TransitGatewayAssociationStateAssociated || StringValue(assoc.TransitGatewayAttachmentId) == "" {
					continue
				}
				id := tableID + "_" + StringValue(assoc.TransitGatewayAttachmentId)
				g.Resources = append(g.Resources, terraformutils.NewResource(
					id,
					id,
					transitGatewayRouteTableAssociationResourceType,
					"aws",
					map[string]string{
						"transit_gateway_attachment_id":  StringValue(assoc.TransitGatewayAttachmentId),
						"transit_gateway_route_table_id": tableID,
					},
					tgwAllowEmptyValues,
					map[string]interface{}{},
				))
			}
		}
	}

	if !isDefaultPropagation && g.selectsRoutingChild(transitGatewayRouteTablePropagationResourceType, tableID) {
		tokens := awsPageTokens{}
		propPages := ec2.NewGetTransitGatewayRouteTablePropagationsPaginator(svc, &ec2.GetTransitGatewayRouteTablePropagationsInput{
			TransitGatewayRouteTableId: rt.TransitGatewayRouteTableId,
		})
		for propPages.HasMorePages() {
			propPage, err := propPages.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := tokens.check("GetTransitGatewayRouteTablePropagations", propPage.NextToken, false); err != nil {
				return err
			}
			for _, prop := range propPage.TransitGatewayRouteTablePropagations {
				reason := importreport.ReasonNotReady
				if prop.State == types.TransitGatewayPropagationStateDisabling || prop.State == types.TransitGatewayPropagationStateDisabled {
					reason = importreport.ReasonDeleted
				}
				g.countUnready(prop.State == types.TransitGatewayPropagationStateEnabled || StringValue(prop.TransitGatewayAttachmentId) == "", "aws_ec2_transit_gateway_route_table_propagation", tableID+"_"+StringValue(prop.TransitGatewayAttachmentId), reason)
				if prop.State != types.TransitGatewayPropagationStateEnabled || StringValue(prop.TransitGatewayAttachmentId) == "" {
					continue
				}
				id := tableID + "_" + StringValue(prop.TransitGatewayAttachmentId)
				g.Resources = append(g.Resources, terraformutils.NewResource(
					id,
					id,
					transitGatewayRouteTablePropagationResourceType,
					"aws",
					map[string]string{
						"transit_gateway_attachment_id":  StringValue(prop.TransitGatewayAttachmentId),
						"transit_gateway_route_table_id": tableID,
					},
					tgwAllowEmptyValues,
					map[string]interface{}{},
				))
			}
		}
	}
	if g.selectsRoutingChild(transitGatewayPrefixListReferenceResourceType, tableID) {
		if err := g.getTransitGatewayPrefixListReferences(svc, tableID); err != nil {
			return err
		}
	}
	if g.selectsRoutingChild(transitGatewayRouteResourceType, tableID) {
		return g.getTransitGatewayStaticRoutes(svc, tableID)
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayConnects(svc ec2.DescribeTransitGatewayConnectsAPIClient) error {
	seen := awsPageTokens{}
	p := ec2.NewDescribeTransitGatewayConnectsPaginator(svc, &ec2.DescribeTransitGatewayConnectsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeTransitGatewayConnects", page.NextToken, false); err != nil {
			return err
		}
		for _, connect := range page.TransitGatewayConnects {
			g.countUnready(transitGatewayAttachmentImportable(connect.State), transitGatewayConnectResourceType, StringValue(connect.TransitGatewayAttachmentId), awsStateReason(string(connect.State)))
			if resource, ok := newTransitGatewayConnectResource(connect); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayConnectPeers(svc ec2.DescribeTransitGatewayConnectPeersAPIClient) error {
	seen := awsPageTokens{}
	p := ec2.NewDescribeTransitGatewayConnectPeersPaginator(svc, &ec2.DescribeTransitGatewayConnectPeersInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeTransitGatewayConnectPeers", page.NextToken, false); err != nil {
			return err
		}
		for _, peer := range page.TransitGatewayConnectPeers {
			g.countUnready(transitGatewayConnectPeerImportable(peer.State), transitGatewayConnectPeerResourceType, StringValue(peer.TransitGatewayConnectPeerId), awsStateReason(string(peer.State)))
			if resource, ok := newTransitGatewayConnectPeerResource(peer); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayMulticastDomains(svc ec2.DescribeTransitGatewayMulticastDomainsAPIClient) error {
	seen := awsPageTokens{}
	p := ec2.NewDescribeTransitGatewayMulticastDomainsPaginator(svc, &ec2.DescribeTransitGatewayMulticastDomainsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeTransitGatewayMulticastDomains", page.NextToken, false); err != nil {
			return err
		}
		for _, domain := range page.TransitGatewayMulticastDomains {
			g.countUnready(transitGatewayMulticastDomainImportable(domain.State), transitGatewayMulticastDomainResourceType, StringValue(domain.TransitGatewayMulticastDomainId), awsStateReason(string(domain.State)))
			if resource, ok := newTransitGatewayMulticastDomainResource(domain); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayMeteringPolicies(svc transitGatewayMeteringPolicyAPIClient, loadPolicies, loadEntries bool) error {
	if !loadPolicies && !loadEntries {
		return nil
	}
	policies, err := listTransitGatewayMeteringPolicies(svc)
	if err != nil {
		return err
	}
	for _, policy := range policies {
		g.countUnready(!loadPolicies || transitGatewayMeteringPolicyImportable(policy.State), transitGatewayMeteringPolicyResourceType, StringValue(policy.TransitGatewayMeteringPolicyId), awsStateReason(string(policy.State)))
		if resource, ok := newTransitGatewayMeteringPolicyResource(policy); ok {
			if loadPolicies {
				g.Resources = append(g.Resources, resource)
			}
			if loadEntries {
				entries, err := listTransitGatewayMeteringPolicyEntries(svc, StringValue(policy.TransitGatewayMeteringPolicyId))
				if err != nil {
					return err
				}
				for _, entry := range entries {
					if resource, ok := newTransitGatewayMeteringPolicyEntryResource(StringValue(policy.TransitGatewayMeteringPolicyId), entry); ok {
						g.Resources = append(g.Resources, resource)
					}
				}
			}
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayPolicyTables(svc *ec2SDKReader, localTGWs map[string]struct{}, loadTables, loadAssociations bool) error {
	if !loadTables && !loadAssociations {
		return nil
	}
	seen := awsPageTokens{}
	tables := awsTypedIDFilterValues(g.Filter, transitGatewayPolicyTableResourceType)
	links := awsTypedIDFilterValues(g.Filter, transitGatewayPolicyTableAssociationType)
	input := &ec2.DescribeTransitGatewayPolicyTablesInput{}
	if (!loadTables || len(tables) > 0) && (!loadAssociations || len(links) > 0) {
		ids := slices.Collect(maps.Keys(tables))
		for link := range links {
			if parent, _, ok := strings.Cut(link, transitGatewayResourceIDSeparator); ok && parent != "" {
				ids = append(ids, parent)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		slices.Sort(ids)
		input.TransitGatewayPolicyTableIds = slices.Compact(ids)
	}
	p := ec2.NewDescribeTransitGatewayPolicyTablesPaginator(svc, input)
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeTransitGatewayPolicyTables", page.NextToken, false); err != nil {
			return err
		}
		for _, table := range page.TransitGatewayPolicyTables {
			if _, owned := localTGWs[StringValue(table.TransitGatewayId)]; !owned {
				continue
			}
			if table.State != types.TransitGatewayPolicyTableStateAvailable {
				g.countUnready(!loadTables, transitGatewayPolicyTableResourceType, StringValue(table.TransitGatewayPolicyTableId), awsStateReason(string(table.State)))
				continue
			}
			id := StringValue(table.TransitGatewayPolicyTableId)
			if loadTables && awsIDFilterAllows(tables, id) {
				if resource, ok := newTransitGatewayPolicyTableResource(table); ok {
					g.Resources = append(g.Resources, resource)
				}
			}
			if loadAssociations && g.selectsRoutingChild(transitGatewayPolicyTableAssociationType, id) {
				if err := g.getTransitGatewayPolicyTableAssociations(svc, id); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayPolicyTableAssociations(svc *ec2SDKReader, policyTableID string) error {
	if policyTableID == "" {
		return nil
	}
	seen := awsPageTokens{}
	p := ec2.NewGetTransitGatewayPolicyTableAssociationsPaginator(svc, &ec2.GetTransitGatewayPolicyTableAssociationsInput{
		TransitGatewayPolicyTableId: aws.String(policyTableID),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetTransitGatewayPolicyTableAssociations", page.NextToken, false); err != nil {
			return err
		}
		for _, association := range page.Associations {
			if StringValue(association.TransitGatewayPolicyTableId) != policyTableID {
				continue
			}
			g.countUnready(association.State == types.TransitGatewayAssociationStateAssociated, transitGatewayPolicyTableAssociationType, transitGatewayCompositeID(policyTableID, StringValue(association.TransitGatewayAttachmentId)), awsStateReason(string(association.State)))
			if resource, ok := newTransitGatewayPolicyTableAssociationResource(association); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayPrefixListReferences(svc *ec2SDKReader, routeTableID string) error {
	if routeTableID == "" {
		return nil
	}
	seen := awsPageTokens{}
	p := ec2.NewGetTransitGatewayPrefixListReferencesPaginator(svc, &ec2.GetTransitGatewayPrefixListReferencesInput{
		TransitGatewayRouteTableId: aws.String(routeTableID),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetTransitGatewayPrefixListReferences", page.NextToken, false); err != nil {
			return err
		}
		for _, reference := range page.TransitGatewayPrefixListReferences {
			if StringValue(reference.TransitGatewayRouteTableId) != routeTableID {
				continue
			}
			g.countUnready(reference.State == types.TransitGatewayPrefixListReferenceStateAvailable, transitGatewayPrefixListReferenceResourceType, transitGatewayCompositeID(routeTableID, StringValue(reference.PrefixListId)), awsStateReason(string(reference.State)))
			if resource, ok := newTransitGatewayPrefixListReferenceResource(reference); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *TransitGatewayGenerator) getTransitGatewayStaticRoutes(svc ec2.SearchTransitGatewayRoutesAPIClient, routeTableID string) error {
	if routeTableID == "" {
		return nil
	}
	seen := awsPageTokens{}
	p := ec2.NewSearchTransitGatewayRoutesPaginator(svc, &ec2.SearchTransitGatewayRoutesInput{
		TransitGatewayRouteTableId: aws.String(routeTableID),
		Filters: []types.Filter{
			{Name: aws.String("type"), Values: []string{string(types.TransitGatewayRouteTypeStatic)}},
			{Name: aws.String("state"), Values: []string{string(types.TransitGatewayRouteStateActive), string(types.TransitGatewayRouteStateBlackhole)}},
		},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("SearchTransitGatewayRoutes", page.NextToken, false); err != nil {
			return err
		}
		for _, route := range page.Routes {
			if resource, ok := newTransitGatewayRouteResource(routeTableID, route); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func newTransitGatewayConnectResource(connect types.TransitGatewayConnect) (terraformutils.Resource, bool) {
	id := StringValue(connect.TransitGatewayAttachmentId)
	if id == "" || !transitGatewayAttachmentImportable(connect.State) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		id,
		transitGatewayResourceName("connect", StringValue(connect.TransitGatewayId), id),
		transitGatewayConnectResourceType,
		"aws",
		map[string]string{
			"transit_gateway_id":      StringValue(connect.TransitGatewayId),
			"transport_attachment_id": StringValue(connect.TransportTransitGatewayAttachmentId),
		},
		tgwAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newTransitGatewayConnectPeerResource(peer types.TransitGatewayConnectPeer) (terraformutils.Resource, bool) {
	id := StringValue(peer.TransitGatewayConnectPeerId)
	if id == "" || !transitGatewayConnectPeerImportable(peer.State) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		id,
		transitGatewayResourceName("connect_peer", StringValue(peer.TransitGatewayAttachmentId), id),
		transitGatewayConnectPeerResourceType,
		"aws",
		map[string]string{
			"transit_gateway_attachment_id": StringValue(peer.TransitGatewayAttachmentId),
		},
		tgwAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newTransitGatewayMulticastDomainResource(domain types.TransitGatewayMulticastDomain) (terraformutils.Resource, bool) {
	id := StringValue(domain.TransitGatewayMulticastDomainId)
	if id == "" || !transitGatewayMulticastDomainImportable(domain.State) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		id,
		transitGatewayResourceName("multicast_domain", StringValue(domain.TransitGatewayId), id),
		transitGatewayMulticastDomainResourceType,
		"aws",
		map[string]string{
			"transit_gateway_id": StringValue(domain.TransitGatewayId),
		},
		tgwAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newTransitGatewayMeteringPolicyResource(policy types.TransitGatewayMeteringPolicy) (terraformutils.Resource, bool) {
	id := StringValue(policy.TransitGatewayMeteringPolicyId)
	transitGatewayID := StringValue(policy.TransitGatewayId)
	if id == "" || transitGatewayID == "" || !transitGatewayMeteringPolicyImportable(policy.State) {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"transit_gateway_id":                 transitGatewayID,
		"transit_gateway_metering_policy_id": id,
	}
	putTransitGatewayStringListAttributes(attributes, "middlebox_attachment_ids", policy.MiddleboxAttachmentIds)
	resource := terraformutils.NewResource(
		id,
		transitGatewayResourceName("metering_policy", transitGatewayID, id),
		transitGatewayMeteringPolicyResourceType,
		"aws",
		attributes,
		tgwAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func newTransitGatewayMeteringPolicyEntryResource(policyID string, entry types.TransitGatewayMeteringPolicyEntry) (terraformutils.Resource, bool) {
	ruleNumber := StringValue(entry.PolicyRuleNumber)
	if policyID == "" || ruleNumber == "" || !transitGatewayMeteringPolicyEntryPayerImportable(entry.MeteredAccount) || entry.State != types.TransitGatewayMeteringPolicyEntryStateAvailable {
		return terraformutils.Resource{}, false
	}
	if _, err := strconv.ParseInt(ruleNumber, 10, 64); err != nil {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"metered_account":                    string(entry.MeteredAccount),
		"policy_rule_number":                 ruleNumber,
		"transit_gateway_metering_policy_id": policyID,
	}
	if entry.MeteringPolicyRule != nil {
		putTransitGatewayString(attributes, "destination_cidr_block", StringValue(entry.MeteringPolicyRule.DestinationCidrBlock))
		putTransitGatewayString(attributes, "destination_port_range", StringValue(entry.MeteringPolicyRule.DestinationPortRange))
		putTransitGatewayString(attributes, "destination_transit_gateway_attachment_id", StringValue(entry.MeteringPolicyRule.DestinationTransitGatewayAttachmentId))
		putTransitGatewayString(attributes, "destination_transit_gateway_attachment_type", string(entry.MeteringPolicyRule.DestinationTransitGatewayAttachmentType))
		putTransitGatewayString(attributes, "protocol", StringValue(entry.MeteringPolicyRule.Protocol))
		putTransitGatewayString(attributes, "source_cidr_block", StringValue(entry.MeteringPolicyRule.SourceCidrBlock))
		putTransitGatewayString(attributes, "source_port_range", StringValue(entry.MeteringPolicyRule.SourcePortRange))
		putTransitGatewayString(attributes, "source_transit_gateway_attachment_id", StringValue(entry.MeteringPolicyRule.SourceTransitGatewayAttachmentId))
		putTransitGatewayString(attributes, "source_transit_gateway_attachment_type", string(entry.MeteringPolicyRule.SourceTransitGatewayAttachmentType))
	}
	id := transitGatewayMeteringPolicyEntryID(policyID, ruleNumber)
	resource := terraformutils.NewResource(
		id,
		transitGatewayResourceName("metering_policy_entry", policyID, ruleNumber),
		transitGatewayMeteringPolicyEntryResourceType,
		"aws",
		attributes,
		tgwAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func newTransitGatewayPolicyTableResource(table types.TransitGatewayPolicyTable) (terraformutils.Resource, bool) {
	id := StringValue(table.TransitGatewayPolicyTableId)
	if id == "" || table.State != types.TransitGatewayPolicyTableStateAvailable {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		id,
		transitGatewayResourceName("policy_table", StringValue(table.TransitGatewayId), id),
		transitGatewayPolicyTableResourceType,
		"aws",
		map[string]string{
			"transit_gateway_id": StringValue(table.TransitGatewayId),
		},
		tgwAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newTransitGatewayPolicyTableAssociationResource(association types.TransitGatewayPolicyTableAssociation) (terraformutils.Resource, bool) {
	policyTableID := StringValue(association.TransitGatewayPolicyTableId)
	attachmentID := StringValue(association.TransitGatewayAttachmentId)
	if policyTableID == "" || attachmentID == "" || association.State != types.TransitGatewayAssociationStateAssociated {
		return terraformutils.Resource{}, false
	}
	id := transitGatewayCompositeID(policyTableID, attachmentID)
	return terraformutils.NewResource(
		id,
		transitGatewayResourceName("policy_table_association", policyTableID, attachmentID),
		transitGatewayPolicyTableAssociationType,
		"aws",
		map[string]string{
			"resource_id":                     StringValue(association.ResourceId),
			"resource_type":                   string(association.ResourceType),
			"transit_gateway_attachment_id":   attachmentID,
			"transit_gateway_policy_table_id": policyTableID,
		},
		tgwAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newTransitGatewayPrefixListReferenceResource(reference types.TransitGatewayPrefixListReference) (terraformutils.Resource, bool) {
	routeTableID := StringValue(reference.TransitGatewayRouteTableId)
	prefixListID := StringValue(reference.PrefixListId)
	if routeTableID == "" || prefixListID == "" || reference.State != types.TransitGatewayPrefixListReferenceStateAvailable {
		return terraformutils.Resource{}, false
	}
	id := transitGatewayCompositeID(routeTableID, prefixListID)
	attributes := map[string]string{
		"prefix_list_id":                 prefixListID,
		"prefix_list_owner_id":           StringValue(reference.PrefixListOwnerId),
		"transit_gateway_route_table_id": routeTableID,
	}
	if !aws.ToBool(reference.Blackhole) {
		if reference.TransitGatewayAttachment == nil || StringValue(reference.TransitGatewayAttachment.TransitGatewayAttachmentId) == "" {
			return terraformutils.Resource{}, false
		}
		attributes["transit_gateway_attachment_id"] = StringValue(reference.TransitGatewayAttachment.TransitGatewayAttachmentId)
	}
	return terraformutils.NewResource(
		id,
		transitGatewayResourceName("prefix_list_reference", routeTableID, prefixListID),
		transitGatewayPrefixListReferenceResourceType,
		"aws",
		attributes,
		tgwAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newTransitGatewayRouteResource(routeTableID string, route types.TransitGatewayRoute) (terraformutils.Resource, bool) {
	destination := StringValue(route.DestinationCidrBlock)
	if routeTableID == "" || destination == "" || !transitGatewayRouteImportable(route) {
		return terraformutils.Resource{}, false
	}
	id := transitGatewayCompositeID(routeTableID, destination)
	attributes := map[string]string{
		"destination_cidr_block":         destination,
		"transit_gateway_route_table_id": routeTableID,
	}
	if len(route.TransitGatewayAttachments) > 0 {
		attributes["transit_gateway_attachment_id"] = StringValue(route.TransitGatewayAttachments[0].TransitGatewayAttachmentId)
	}
	return terraformutils.NewResource(
		id,
		transitGatewayResourceName("route", routeTableID, destination),
		transitGatewayRouteResourceType,
		"aws",
		attributes,
		tgwAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func transitGatewayAttachmentImportable(state types.TransitGatewayAttachmentState) bool {
	switch state {
	case types.TransitGatewayAttachmentStateDeleting,
		types.TransitGatewayAttachmentStateDeleted,
		types.TransitGatewayAttachmentStateRejecting,
		types.TransitGatewayAttachmentStateRejected,
		types.TransitGatewayAttachmentStateFailing,
		types.TransitGatewayAttachmentStateFailed:
		return false
	default:
		return true
	}
}

func transitGatewayConnectPeerImportable(state types.TransitGatewayConnectPeerState) bool {
	switch state {
	case types.TransitGatewayConnectPeerStateDeleting,
		types.TransitGatewayConnectPeerStateDeleted:
		return false
	default:
		return true
	}
}

func transitGatewayMulticastDomainImportable(state types.TransitGatewayMulticastDomainState) bool {
	switch state {
	case types.TransitGatewayMulticastDomainStateDeleting,
		types.TransitGatewayMulticastDomainStateDeleted:
		return false
	default:
		return true
	}
}

func transitGatewayMeteringPolicyImportable(state types.TransitGatewayMeteringPolicyState) bool {
	return state == types.TransitGatewayMeteringPolicyStateAvailable
}

func transitGatewayRouteImportable(route types.TransitGatewayRoute) bool {
	if route.Type != types.TransitGatewayRouteTypeStatic {
		return false
	}
	switch route.State {
	case types.TransitGatewayRouteStateActive, types.TransitGatewayRouteStateBlackhole:
		return true
	default:
		return false
	}
}

func transitGatewayMeteringPolicyEntryPayerImportable(payer types.TransitGatewayMeteringPayerType) bool {
	switch payer {
	case types.TransitGatewayMeteringPayerTypeSourceAttachmentOwner,
		types.TransitGatewayMeteringPayerTypeDestinationAttachmentOwner,
		types.TransitGatewayMeteringPayerTypeTransitGatewayOwner:
		return true
	default:
		return false
	}
}

func transitGatewayCompositeID(parts ...string) string {
	return strings.Join(parts, transitGatewayResourceIDSeparator)
}

func transitGatewayMeteringPolicyEntryID(policyID, ruleNumber string) string {
	return strings.Join([]string{policyID, ruleNumber}, transitGatewayMeteringPolicyEntryIDSeparator)
}

func transitGatewayResourceName(parts ...string) string {
	return awsResourceNameWithLengths(parts...)
}

func putTransitGatewayString(attributes map[string]string, key, value string) {
	if value != "" {
		attributes[key] = value
	}
}

func putTransitGatewayStringListAttributes(attributes map[string]string, key string, values []string) {
	attributes[key+".#"] = strconv.Itoa(len(values))
	for i, value := range values {
		attributes[key+"."+strconv.Itoa(i)] = value
	}
}

func listTransitGatewayMeteringPolicies(svc transitGatewayMeteringPolicyAPIClient) ([]types.TransitGatewayMeteringPolicy, error) {
	seen := awsPageTokens{}
	input := &ec2.DescribeTransitGatewayMeteringPoliciesInput{}
	var policies []types.TransitGatewayMeteringPolicy
	for {
		page, err := svc.DescribeTransitGatewayMeteringPolicies(context.TODO(), input)
		if err != nil {
			return nil, err
		}
		if err := seen.check("DescribeTransitGatewayMeteringPolicies", page.NextToken, false); err != nil {
			return nil, err
		}
		policies = append(policies, page.TransitGatewayMeteringPolicies...)
		if !awsHasMorePages(page.NextToken) {
			return policies, nil
		}
		input.NextToken = page.NextToken
	}
}

func listTransitGatewayMeteringPolicyEntries(svc transitGatewayMeteringPolicyAPIClient, policyID string) ([]types.TransitGatewayMeteringPolicyEntry, error) {
	if policyID == "" {
		return nil, nil
	}
	seen := awsPageTokens{}
	input := &ec2.GetTransitGatewayMeteringPolicyEntriesInput{
		TransitGatewayMeteringPolicyId: aws.String(policyID),
	}
	var entries []types.TransitGatewayMeteringPolicyEntry
	for {
		page, err := svc.GetTransitGatewayMeteringPolicyEntries(context.TODO(), input)
		if err != nil {
			return nil, err
		}
		if err := seen.check("GetTransitGatewayMeteringPolicyEntries", page.NextToken, false); err != nil {
			return nil, err
		}
		entries = append(entries, page.TransitGatewayMeteringPolicyEntries...)
		if !awsHasMorePages(page.NextToken) {
			return entries, nil
		}
		input.NextToken = page.NextToken
	}
}

func (g *TransitGatewayGenerator) shouldLoadTransitGatewayResource(serviceNames ...string) bool {
	if !g.hasTransitGatewayTypedFilter() {
		return true
	}
	return shouldLoadAWSResourceForTypedFilters(g.Filter, serviceNames...)
}

func (g *TransitGatewayGenerator) hasTransitGatewayTypedFilter() bool {
	for _, filter := range g.Filter {
		if filter.ServiceName == "" {
			continue
		}
		serviceName := normalizeAWSFilterServiceName(filter.ServiceName)
		if serviceName == "ec2_transit_gateway" || strings.HasPrefix(serviceName, "ec2_transit_gateway_") {
			return true
		}
	}
	return false
}

// Generate TerraformResources from AWS API
func (g *TransitGatewayGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	g.Resources = []terraformutils.Resource{}

	loadTransitGateways := g.shouldLoadTransitGatewayResource(transitGatewayResourceType)
	loadPeeringAttachments := g.shouldLoadTransitGatewayResource(transitGatewayPeeringAttachmentResourceType)
	// Seeing the remote side does not establish ownership of its acceptance.
	loadPeeringAttachmentAccepters := len(awsTypedIDFilterValues(g.Filter, transitGatewayPeeringAttachmentAccepterType)) > 0
	loadPeeringResources := loadPeeringAttachments || loadPeeringAttachmentAccepters
	loadVpcAttachments := g.shouldLoadTransitGatewayResource(transitGatewayVpcAttachmentResourceType)
	var accountID string
	loadRouting := g.shouldLoadTransitGatewayResource(transitGatewayRouteTableResourceType, transitGatewayRouteTableAssociationResourceType,
		transitGatewayRouteTablePropagationResourceType, transitGatewayPrefixListReferenceResourceType, transitGatewayRouteResourceType)
	loadPolicyTables := g.shouldLoadTransitGatewayResource(transitGatewayPolicyTableResourceType)
	loadPolicyTableAssociations := g.shouldLoadTransitGatewayResource(transitGatewayPolicyTableAssociationType)
	loadGateways := loadTransitGateways || loadPeeringResources || loadRouting || loadPolicyTables || loadPolicyTableAssociations
	if loadGateways || loadVpcAttachments {
		account, err := g.getAccountNumber(config)
		if err != nil {
			return err
		}
		accountID = StringValue(account)
		if accountID == "" {
			return fmt.Errorf("missing account ID for transit gateway discovery")
		}
	}
	localTGWs := map[string]struct{}{}
	if loadGateways {
		var err error
		localTGWs, err = g.getTransitGateways(svc, accountID, loadTransitGateways)
		if err != nil {
			return err
		}
	}
	if loadRouting {
		if err := g.getTransitGatewayRouteTables(svc, localTGWs, func(rt types.TransitGatewayRouteTable) error {
			return g.getTransitGatewayRouteTableChildren(svc, rt)
		}); err != nil {
			return err
		}
	}
	if loadVpcAttachments {
		if err := g.getTransitGatewayVpcAttachments(svc, accountID); err != nil {
			return err
		}
	}
	if g.shouldLoadTransitGatewayResource(transitGatewayConnectResourceType) {
		if err := g.getTransitGatewayConnects(svc); err != nil {
			return err
		}
	}
	if g.shouldLoadTransitGatewayResource(transitGatewayConnectPeerResourceType) {
		if err := g.getTransitGatewayConnectPeers(svc); err != nil {
			return err
		}
	}
	if g.shouldLoadTransitGatewayResource(transitGatewayMulticastDomainResourceType) {
		if err := g.getTransitGatewayMulticastDomains(svc); err != nil {
			return err
		}
	}
	loadMeteringPolicies := g.shouldLoadTransitGatewayResource(transitGatewayMeteringPolicyResourceType)
	loadMeteringPolicyEntries := g.shouldLoadTransitGatewayResource(transitGatewayMeteringPolicyEntryResourceType)
	if loadMeteringPolicies || loadMeteringPolicyEntries {
		if err := g.getTransitGatewayMeteringPolicies(svc, loadMeteringPolicies, loadMeteringPolicyEntries); err != nil {
			return err
		}
	}
	if loadPeeringResources {
		if err := g.getTransitGatewayPeeringAttachments(svc, localTGWs, loadPeeringAttachments, loadPeeringAttachmentAccepters); err != nil {
			return err
		}
	}
	if loadPolicyTables || loadPolicyTableAssociations {
		if err := g.getTransitGatewayPolicyTables(svc, localTGWs, loadPolicyTables, loadPolicyTableAssociations); err != nil {
			return err
		}
	}
	return nil
}
