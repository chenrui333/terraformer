// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"net/netip"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	for _, kind := range []string{transitGatewayRouteTableResourceType, transitGatewayRouteResourceType, transitGatewayRouteTableAssociationResourceType, transitGatewayRouteTablePropagationResourceType} {
		registerInventory(kind, "ec2:DescribeTransitGatewayRouteTables", readNetworkTransitTables)
	}
}

// DescribeTransitGatewayRouteTables has no owner field. Neither visibility
// nor a default-table flag proves ownership, even for an explicit route.
func readNetworkTransitTables(ctx context.Context, cfg aws.Config, _ string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	tables, _ := inventory.Lookup(transitGatewayRouteTableResourceType)
	gateways, _ := inventory.Lookup("aws_ec2_transit_gateway")
	seen := map[string]bool{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeTransitGatewayRouteTables(ctx, &ec2.DescribeTransitGatewayRouteTablesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.TransitGatewayRouteTables == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.TransitGatewayRouteTables {
			t := &p.TransitGatewayRouteTables[i]
			id, gateway := aws.ToString(t.TransitGatewayRouteTableId), aws.ToString(t.TransitGatewayId)
			if !tables.StateID.MatchString(id) || !gateways.StateID.MatchString(gateway) || seen[id] {
				c.Status = inventory.Incomplete
				continue
			}
			seen[id] = true
			if c.Type == transitGatewayRouteTableResourceType {
				fields := map[string]string{"state": string(t.State)}
				if t.DefaultAssociationRouteTable != nil {
					fields["default_association"] = strconv.FormatBool(*t.DefaultAssociationRouteTable)
				}
				if t.DefaultPropagationRouteTable != nil {
					fields["default_propagation"] = strconv.FormatBool(*t.DefaultPropagationRouteTable)
				}
				item := networkItem(c, "", id, "", false, fields)
				networkVisibleTarget(item, "gateway", "aws_ec2_transit_gateway", gateway)
				continue
			}
			if err := networkTransitChildren(ctx, client, c, id); err != nil {
				c.Status = inventory.Incomplete
				if awsDenied(err) && !awsCredentialRefreshFailed(err) {
					continue
				}
				return nil, err
			}
		}
		return p.NextToken, nil
	})
}

func networkTransitChildren(ctx context.Context, client *ec2SDKReader, c *inventory.Collection, table string) error {
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case transitGatewayRouteTableAssociationResourceType:
			p, err := client.GetTransitGatewayRouteTableAssociations(ctx, &ec2.GetTransitGatewayRouteTableAssociationsInput{TransitGatewayRouteTableId: &table, NextToken: token})
			if err != nil {
				return nil, err
			}
			if p.Associations == nil {
				c.Status = inventory.Incomplete
			}
			for _, a := range p.Associations {
				if a.TransitGatewayRouteTableId != nil && *a.TransitGatewayRouteTableId != table {
					c.Status = inventory.Incomplete
					continue
				}
				networkTransitBinding(c, table, aws.ToString(a.TransitGatewayAttachmentId), a.ResourceType, string(a.State))
			}
			return p.NextToken, nil
		case transitGatewayRouteTablePropagationResourceType:
			p, err := client.GetTransitGatewayRouteTablePropagations(ctx, &ec2.GetTransitGatewayRouteTablePropagationsInput{TransitGatewayRouteTableId: &table, NextToken: token})
			if err != nil {
				return nil, err
			}
			if p.TransitGatewayRouteTablePropagations == nil {
				c.Status = inventory.Incomplete
			}
			for _, a := range p.TransitGatewayRouteTablePropagations {
				if a.TransitGatewayRouteTableAnnouncementId != nil {
					// An announcement is not an attachment propagation.
					continue
				}
				networkTransitBinding(c, table, aws.ToString(a.TransitGatewayAttachmentId), a.ResourceType, string(a.State))
			}
			return p.NextToken, nil
		default:
			p, err := client.SearchTransitGatewayRoutes(ctx, &ec2.SearchTransitGatewayRoutesInput{
				TransitGatewayRouteTableId: &table, NextToken: token,
				Filters: []types.Filter{{Name: aws.String("type"), Values: []string{"static"}}},
			})
			if err != nil {
				return nil, err
			}
			if p.Routes == nil || aws.ToBool(p.AdditionalRoutesAvailable) && aws.ToString(p.NextToken) == "" {
				c.Status = inventory.Incomplete
			}
			for i := range p.Routes {
				networkTransitRoute(c, table, &p.Routes[i])
			}
			return p.NextToken, nil
		}
	})
}

func networkTransitBinding(c *inventory.Collection, table, attachment string, kind types.TransitGatewayAttachmentResourceType, state string) {
	if !networkTransitAttachmentID(attachment) || kind == "" || state == "" {
		c.Status = inventory.Incomplete
		return
	}
	item := networkItem(c, "", table+"/"+attachment, "", false, map[string]string{"state": state, "resource_type": string(kind)})
	networkVisibleTarget(item, "table", transitGatewayRouteTableResourceType, table)
	networkTransitTarget(item, attachment, kind)
}

func networkTransitRoute(c *inventory.Collection, table string, route *types.TransitGatewayRoute) {
	// Prefix-list references have their own lifecycle and can expand to many CIDRs.
	if route.PrefixListId != nil {
		return
	}
	destination, err := netip.ParsePrefix(aws.ToString(route.DestinationCidrBlock))
	if err != nil || destination != destination.Masked() || route.Type != types.TransitGatewayRouteTypeStatic || route.State == "" {
		c.Status = inventory.Incomplete
		return
	}
	cidr := destination.String()
	item := networkItem(c, "", table+"/"+cidr, "", false, map[string]string{"state": string(route.State), "destination_cidr": cidr})
	networkVisibleTarget(item, "table", transitGatewayRouteTableResourceType, table)
	if route.State == types.TransitGatewayRouteStateActive && len(route.TransitGatewayAttachments) == 0 {
		c.Status = inventory.Incomplete
	}
	for _, a := range route.TransitGatewayAttachments {
		id := aws.ToString(a.TransitGatewayAttachmentId)
		if !networkTransitAttachmentID(id) || a.ResourceType == "" {
			c.Status = inventory.Incomplete
			continue
		}
		networkTransitTarget(item, id, a.ResourceType)
	}
}

func networkTransitAttachmentID(id string) bool {
	spec, _ := inventory.Lookup("aws_ec2_transit_gateway_vpc_attachment")
	return spec.StateID.MatchString(id)
}

func networkTransitTarget(item *inventory.Resource, id string, kind types.TransitGatewayAttachmentResourceType) {
	if kind == types.TransitGatewayAttachmentResourceTypeVpc {
		networkVisibleTarget(item, "attachment", "aws_ec2_transit_gateway_vpc_attachment", id)
	} else {
		item.Dependencies = append(item.Dependencies, id)
	}
}
