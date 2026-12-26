// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"cmp"
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

func init() {
	registerInventory("aws_vpn_gateway", "ec2:DescribeVpnGateways", readRoutingVPNGateways)
	registerInventory("aws_customer_gateway", "ec2:DescribeCustomerGateways", readRoutingCustomerGateways)
	registerInventory("aws_vpc_endpoint_connection_notification", "ec2:DescribeVpcEndpointConnectionNotifications", readRoutingNotifications)
}

// Neither gateway API is paginated or returns an owner. Do not enrich via
// DescribeVpnConnections: its response can contain tunnel credentials.
func readRoutingVPNGateways(ctx context.Context, cfg aws.Config, _ string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	p, err := client.DescribeVpnGateways(ctx, &ec2.DescribeVpnGatewaysInput{})
	if err != nil {
		return err
	}
	if p.VpnGateways == nil {
		c.Status = inventory.Incomplete
	}
	for _, g := range p.VpnGateways {
		fields := map[string]string{"state": string(g.State), "type": string(g.Type)}
		dataInt(fields, "amazon_side_asn", g.AmazonSideAsn, false)
		item := networkItem(c, "", aws.ToString(g.VpnGatewayId), "", false, fields)
		if item == nil {
			continue
		}
		for _, attachment := range g.VpcAttachments {
			if attachment.State == types.AttachmentStatusAttached {
				routingTarget(c, item, "vpc", "aws_vpc", aws.ToString(attachment.VpcId), "", "")
			}
		}
	}
	return nil
}

func readRoutingCustomerGateways(ctx context.Context, cfg aws.Config, _ string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	p, err := client.DescribeCustomerGateways(ctx, &ec2.DescribeCustomerGatewaysInput{})
	if err != nil {
		return err
	}
	if p.CustomerGateways == nil {
		c.Status = inventory.Incomplete
	}
	for _, g := range p.CustomerGateways {
		fields := map[string]string{"state": aws.ToString(g.State), "type": aws.ToString(g.Type)}
		// EC2 returns numbers above 2147483647 in the extended field.
		inventory.SetOptional(fields, "bgp_asn", cmp.Or(aws.ToString(g.BgpAsnExtended), aws.ToString(g.BgpAsn)), false)
		networkItem(c, "", aws.ToString(g.CustomerGatewayId), "", false, fields)
	}
	return nil
}

func routingTarget(c *inventory.Collection, item *inventory.Resource, relation, kind, id, owner, region string) {
	spec, _ := inventory.Lookup(kind)
	if !spec.StateID.MatchString(id) || owner != "" && !networkAccount(owner) {
		c.Status = inventory.Incomplete
		return
	}
	item.Links = append(item.Links, inventory.Link{Relation: relation, Type: kind, ID: id, Account: owner, Region: region, Inferred: owner == ""})
}

var routingTopicName = lazyregexp.New(`^[A-Za-z0-9_-]{1,256}(?:\.fifo)?$`)

func readRoutingNotifications(ctx context.Context, cfg aws.Config, _ string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	partition := inventory.AWSPartition(cfg.Region)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeVpcEndpointConnectionNotifications(ctx, &ec2.DescribeVpcEndpointConnectionNotificationsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.ConnectionNotificationSet == nil {
			c.Status = inventory.Incomplete
		}
		for _, n := range p.ConnectionNotificationSet {
			item := networkItem(c, "", aws.ToString(n.ConnectionNotificationId), "", false, map[string]string{"state": string(n.ConnectionNotificationState)})
			if item == nil {
				continue
			}
			if n.VpcEndpointId != nil {
				routingTarget(c, item, "endpoint", "aws_vpc_endpoint", *n.VpcEndpointId, "", "")
			}
			if n.ServiceId != nil {
				region := aws.ToString(n.ServiceRegion)
				if region != "" && inventory.AWSPartition(region) != partition {
					c.Status = inventory.Incomplete
				} else {
					routingTarget(c, item, "service", "aws_vpc_endpoint_service", *n.ServiceId, "", region)
				}
			} else if n.VpcEndpointId == nil {
				c.Status = inventory.Incomplete
			}
			id := aws.ToString(n.ConnectionNotificationArn)
			topic, err := arn.Parse(id)
			if err != nil || topic.Service != "sns" || topic.Partition != partition || inventory.AWSPartition(topic.Region) != partition || !networkAccount(topic.AccountID) || !routingTopicName.MatchString(topic.Resource) {
				c.Status = inventory.Incomplete
				continue
			}
			item.Links = append(item.Links, inventory.Link{Relation: "topic", Type: "aws_sns_topic", ID: id, Account: topic.AccountID, Region: topic.Region})
		}
		return p.NextToken, nil
	})
}
