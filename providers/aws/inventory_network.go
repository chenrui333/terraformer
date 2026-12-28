// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ram"
	ramtypes "github.com/aws/aws-sdk-go-v2/service/ram/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	dnsschemas "github.com/aws/aws-sdk-go-v2/service/route53/schemas"
	dns "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_route_table", "ec2:DescribeRouteTables", readNetworkRouteTables)
	registerInventory("aws_route_table_association", "ec2:DescribeRouteTables", readNetworkRouteTables)
	registerInventory("aws_egress_only_internet_gateway", "ec2:DescribeEgressOnlyInternetGateways", readNetworkEgressOnlyInternetGateways)
	registerInventory("aws_internet_gateway", "ec2:DescribeInternetGateways", readNetworkInternetGateways)
	registerInventory("aws_eip", "ec2:DescribeAddresses", readNetworkAddresses)
	registerInventory("aws_nat_gateway", "ec2:DescribeNatGateways", readNetworkNatGateways)
	registerInventory("aws_network_acl", "ec2:DescribeNetworkAcls", readNetworkACLs)
	registerInventory("aws_vpc_security_group_ingress_rule", "ec2:DescribeSecurityGroupRules", readNetworkSecurityGroupRules)
	registerInventory("aws_vpc_security_group_egress_rule", "ec2:DescribeSecurityGroupRules", readNetworkSecurityGroupRules)
	registerInventory("aws_ec2_managed_prefix_list", "ec2:DescribeManagedPrefixLists", readNetworkManagedPrefixLists)
	registerInventory("aws_vpc_endpoint", "ec2:DescribeVpcEndpoints", readNetworkVpcEndpoints)
	registerInventory("aws_vpc_endpoint_service", "ec2:DescribeVpcEndpointServiceConfigurations", readNetworkVpcEndpointServiceConfigurations)
	registerInventory("aws_vpc_peering_connection", "ec2:DescribeVpcPeeringConnections", readNetworkVpcPeeringConnections)
	registerInventory("aws_ec2_transit_gateway", "ec2:DescribeTransitGateways", readNetworkTransitGateways)
	registerInventory("aws_ec2_transit_gateway_vpc_attachment", "ec2:DescribeTransitGatewayAttachments", readNetworkTransitGatewayAttachments)
	registerInventory("aws_ram_resource_share", "ram:GetResourceShares", readNetworkResourceShares)
	registerInventory("aws_route53_zone", "route53:ListHostedZones", readNetworkHostedZones)
	registerInventory("aws_route53_record", "route53:ListResourceRecordSets", readNetworkHostedZones)
}

// Some Describe APIs return shared objects or no owner at all. Never
// substitute the caller for a missing owner or the owner of a related ENI.
func networkItem(c *inventory.Collection, account, id, owner string, managed bool, config map[string]string) *inventory.Resource {
	spec, _ := inventory.Lookup(c.Type)
	if id == "" || spec.StateID != nil && !spec.StateID.MatchString(id) {
		c.Status = inventory.Incomplete
		return nil
	}
	item := inventory.Resource{ID: id, Config: config}
	switch {
	case owner == "AWS" || managed:
		item.Ownership = "external"
		item.Evidence = []string{"provider-managed"}
	case owner == "":
		item.Ownership = "unknown"
		item.Evidence = []string{inventory.OwnerUnverified}
	case owner == account:
		item.Ownership = "account"
		item.Evidence = []string{"caller-account"}
	default:
		item.Ownership = "external"
		item.Evidence = []string{"foreign-account"}
	}
	if owner != "" && owner != "AWS" && owner != account {
		if !networkAccount(owner) {
			c.Status = inventory.Incomplete
			return nil
		}
		item.OwnerAccount = owner
	}
	c.Resources = append(c.Resources, item)
	return &c.Resources[len(c.Resources)-1]
}

func networkAccount(id string) bool { return len(id) == 12 && strings.Trim(id, "0123456789") == "" }

func networkActive(item *inventory.Resource, active bool) {
	if item != nil && item.Ownership == "account" && !active {
		item.Ownership = "unknown"
		item.Evidence = []string{"not-active"}
	}
}

// Missing owner information resolves against the local observation only.
// A shared subnet or peer need not belong to the source account.
func networkLink(item *inventory.Resource, relation, kind, id, owner string) {
	if id != "" {
		item.Links = append(item.Links, inventory.Link{Type: kind, Relation: relation, ID: id, Account: owner, Inferred: owner == ""})
	}
}

func networkVisibleTarget(item *inventory.Resource, relation, kind, id string) {
	networkLink(item, relation, kind, id, "")
}

func networkGateway(item *inventory.Resource, relation, id, owner string) {
	switch {
	case strings.HasPrefix(id, "igw-"):
		networkLink(item, relation, "aws_internet_gateway", id, owner)
	case strings.HasPrefix(id, "vgw-"):
		networkLink(item, relation, "aws_vpn_gateway", id, owner)
	case strings.HasPrefix(id, "vpce-"):
		networkLink(item, relation, "aws_vpc_endpoint", id, owner)
	case id != "" && id != "local":
		item.Dependencies = append(item.Dependencies, id)
	}
}

func networkRoutes(item *inventory.Resource, table *types.RouteTable, owner string) {
	networkLink(item, "vpc", "aws_vpc", aws.ToString(table.VpcId), owner)
	for _, v := range table.PropagatingVgws {
		networkGateway(item, "propagates", aws.ToString(v.GatewayId), owner)
	}
	for i := range table.Routes {
		r := &table.Routes[i]
		networkGateway(item, "route", aws.ToString(r.GatewayId), owner)
		networkLink(item, "route", "aws_egress_only_internet_gateway", aws.ToString(r.EgressOnlyInternetGatewayId), owner)
		networkLink(item, "route", "aws_nat_gateway", aws.ToString(r.NatGatewayId), owner)
		networkVisibleTarget(item, "route", "aws_vpc_peering_connection", aws.ToString(r.VpcPeeringConnectionId))
		networkVisibleTarget(item, "route", "aws_ec2_transit_gateway", aws.ToString(r.TransitGatewayId))
		networkVisibleTarget(item, "destination", "aws_ec2_managed_prefix_list", aws.ToString(r.DestinationPrefixListId))
		networkLink(item, "route", "aws_network_interface", aws.ToString(r.NetworkInterfaceId), aws.ToString(r.InstanceOwnerId))
		networkLink(item, "route", "aws_instance", aws.ToString(r.InstanceId), aws.ToString(r.InstanceOwnerId))
		for _, id := range []*string{r.CarrierGatewayId, r.LocalGatewayId, r.CoreNetworkArn, r.OdbNetworkArn} {
			if id != nil && *id != "" {
				item.Dependencies = append(item.Dependencies, *id)
			}
		}
	}
}

func networkTable(c *inventory.Collection, account string, t *types.RouteTable) {
	id, owner := aws.ToString(t.RouteTableId), aws.ToString(t.OwnerId)
	spec, _ := inventory.Lookup("aws_route_table")
	if !spec.StateID.MatchString(id) || !networkAccount(owner) || aws.ToString(t.VpcId) == "" {
		c.Status = inventory.Incomplete
		return
	}
	main := false
	for _, a := range t.Associations {
		if a.Main == nil || a.RouteTableId != nil && *a.RouteTableId != id {
			c.Status = inventory.Incomplete
			continue
		}
		if *a.Main {
			main = true
			continue
		}
		if c.Type != "aws_route_table_association" {
			continue
		}
		subnet, gateway := aws.ToString(a.SubnetId), aws.ToString(a.GatewayId)
		if (subnet == "") == (gateway == "") {
			c.Status = inventory.Incomplete
			continue
		}
		state := ""
		if a.AssociationState != nil {
			state = string(a.AssociationState.State)
		}
		item := networkItem(c, account, aws.ToString(a.RouteTableAssociationId), owner, false, map[string]string{"state": state})
		networkActive(item, state == string(types.RouteTableAssociationStateCodeAssociated))
		if item != nil {
			networkLink(item, "table", "aws_route_table", id, owner)
			networkLink(item, "subnet", "aws_subnet", subnet, owner)
			networkGateway(item, "gateway", gateway, owner)
		}
	}
	if c.Type == "aws_route_table" {
		item := networkItem(c, account, id, owner, main, map[string]string{"main": strconv.FormatBool(main), "route_count": strconv.Itoa(len(t.Routes))})
		if item != nil {
			item.VetControllers(ec2TagMap(t.Tags))
			networkRoutes(item, t, owner)
		}
	}
}

func readNetworkRouteTables(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.RouteTables == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.RouteTables {
			v := &p.RouteTables[i]
			networkTable(c, account, v)
		}
		return p.NextToken, nil
	})
}

// Attachment is the only setting of an internet gateway. The attached VPC is
// a link, which can stay unresolved when the VPC was not scanned.
func networkAttached(attachments []types.InternetGatewayAttachment) map[string]string {
	fields := map[string]string{}
	if attachments != nil {
		fields["attached"] = strconv.FormatBool(len(attachments) != 0)
	}
	return fields
}

func readNetworkEgressOnlyInternetGateways(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeEgressOnlyInternetGateways(ctx, &ec2.DescribeEgressOnlyInternetGatewaysInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.EgressOnlyInternetGateways == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.EgressOnlyInternetGateways {
			v := &p.EgressOnlyInternetGateways[i]
			item := networkItem(c, account, aws.ToString(v.EgressOnlyInternetGatewayId), "", false, networkAttached(v.Attachments))
			if item != nil {
				item.VetControllers(ec2TagMap(v.Tags))
				for _, a := range v.Attachments {
					networkLink(item, "vpc", "aws_vpc", aws.ToString(a.VpcId), "")
				}
			}
		}
		return p.NextToken, nil
	})
}

func readNetworkInternetGateways(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeInternetGateways(ctx, &ec2.DescribeInternetGatewaysInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.InternetGateways == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.InternetGateways {
			v := &p.InternetGateways[i]
			owner := aws.ToString(v.OwnerId)
			item := networkItem(c, account, aws.ToString(v.InternetGatewayId), owner, false, networkAttached(v.Attachments))
			if item != nil {
				item.VetControllers(ec2TagMap(v.Tags))
				for _, a := range v.Attachments {
					networkLink(item, "vpc", "aws_vpc", aws.ToString(a.VpcId), owner)
				}
			}
		}
		return p.NextToken, nil
	})
}

func readNetworkAddresses(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	p, err := client.DescribeAddresses(ctx, &ec2.DescribeAddressesInput{})
	if err != nil {
		return err
	}
	if p.Addresses == nil {
		c.Status = inventory.Incomplete
	}
	for i := range p.Addresses {
		v := &p.Addresses[i]
		item := networkItem(c, account, aws.ToString(v.AllocationId), account, v.ServiceManaged != "", map[string]string{"domain": string(v.Domain)})
		if item != nil {
			networkLink(item, "interface", "aws_network_interface", aws.ToString(v.NetworkInterfaceId), aws.ToString(v.NetworkInterfaceOwnerId))
			networkLink(item, "instance", "aws_instance", aws.ToString(v.InstanceId), aws.ToString(v.NetworkInterfaceOwnerId))
		}
	}
	return nil
}

func readNetworkNatGateways(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeNatGateways(ctx, &ec2.DescribeNatGatewaysInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.NatGateways == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.NatGateways {
			v := &p.NatGateways[i]
			item := networkItem(c, account, aws.ToString(v.NatGatewayId), "", false, map[string]string{"state": string(v.State), "connectivity_type": string(v.ConnectivityType)})
			if item != nil {
				item.VetControllers(ec2TagMap(v.Tags))
				networkLink(item, "vpc", "aws_vpc", aws.ToString(v.VpcId), "")
				networkLink(item, "subnet", "aws_subnet", aws.ToString(v.SubnetId), "")
				networkLink(item, "table", "aws_route_table", aws.ToString(v.RouteTableId), "")
				if v.AvailabilityMode != "" {
					item.Config["availability_mode"] = string(v.AvailabilityMode)
				}
				if v.NatGatewayAddresses != nil {
					item.Config["address_count"] = strconv.Itoa(len(v.NatGatewayAddresses))
				}
				for _, a := range v.NatGatewayAddresses {
					networkVisibleTarget(item, "interface", "aws_network_interface", aws.ToString(a.NetworkInterfaceId))
					networkLink(item, "allocation", "aws_eip", aws.ToString(a.AllocationId), "")
				}
			}
		}
		return p.NextToken, nil
	})
}

func readNetworkACLs(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeNetworkAcls(ctx, &ec2.DescribeNetworkAclsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.NetworkAcls == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.NetworkAcls {
			v := &p.NetworkAcls[i]
			owner := aws.ToString(v.OwnerId)
			if v.IsDefault == nil || aws.ToString(v.VpcId) == "" {
				c.Status = inventory.Incomplete
				continue
			}
			item := networkItem(c, account, aws.ToString(v.NetworkAclId), owner, *v.IsDefault, map[string]string{"default": strconv.FormatBool(*v.IsDefault), "entry_count": strconv.Itoa(len(v.Entries))})
			if item != nil {
				item.VetControllers(ec2TagMap(v.Tags))
				networkLink(item, "vpc", "aws_vpc", aws.ToString(v.VpcId), owner)
				for _, a := range v.Associations {
					networkLink(item, "subnet", "aws_subnet", aws.ToString(a.SubnetId), owner)
				}
			}
		}
		return p.NextToken, nil
	})
}

func readNetworkSecurityGroupRules(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeSecurityGroupRules(ctx, &ec2.DescribeSecurityGroupRulesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.SecurityGroupRules == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.SecurityGroupRules {
			v := &p.SecurityGroupRules[i]
			if v.IsEgress == nil || aws.ToString(v.GroupId) == "" || aws.ToString(v.SecurityGroupRuleId) == "" {
				c.Status = inventory.Incomplete
				continue
			}
			if *v.IsEgress != (c.Type == "aws_vpc_security_group_egress_rule") {
				continue
			}
			fields := map[string]string{"protocol": aws.ToString(v.IpProtocol)}
			if v.FromPort != nil {
				fields["from_port"] = strconv.Itoa(int(*v.FromPort))
			}
			if v.ToPort != nil {
				fields["to_port"] = strconv.Itoa(int(*v.ToPort))
			}
			// Every rule has exactly one peer: a range, a prefix list or a group.
			// Once one is reported, the others are known to be unused.
			ref := v.ReferencedGroupInfo
			peered := v.CidrIpv4 != nil || v.CidrIpv6 != nil || v.PrefixListId != nil || ref != nil
			inventory.SetOptional(fields, "cidr_ipv4", aws.ToString(v.CidrIpv4), v.CidrIpv4 == nil && peered)
			inventory.SetOptional(fields, "cidr_ipv6", aws.ToString(v.CidrIpv6), v.CidrIpv6 == nil && peered)
			inventory.SetOptional(fields, "peering_status", "", peered && (ref == nil || ref.VpcPeeringConnectionId == nil))
			// The group owner is not proof the rule was user-created: even a
			// non-default group starts with implicit outbound rules.
			owner := aws.ToString(v.GroupOwnerId)
			ruleOwner := owner
			if ruleOwner == account {
				ruleOwner = ""
			}
			item := networkItem(c, account, aws.ToString(v.SecurityGroupRuleId), ruleOwner, false, fields)
			if item != nil {
				networkLink(item, "group", "aws_security_group", aws.ToString(v.GroupId), owner)
				networkVisibleTarget(item, "prefix", "aws_ec2_managed_prefix_list", aws.ToString(v.PrefixListId))
				if ref != nil {
					peerOwner := aws.ToString(ref.UserId)
					if peerOwner != "" && !networkAccount(peerOwner) {
						c.Status = inventory.Incomplete
						peerOwner = ""
					}
					networkLink(item, "peer", "aws_security_group", aws.ToString(ref.GroupId), peerOwner)
					// The security group owner need not own a shared VPC.
					networkVisibleTarget(item, "peer-vpc", "aws_vpc", aws.ToString(ref.VpcId))
					if ref.PeeringStatus != nil {
						fields["peering_status"] = *ref.PeeringStatus
					}
					networkVisibleTarget(item, "peering", "aws_vpc_peering_connection", aws.ToString(ref.VpcPeeringConnectionId))
				}
			}
		}
		return p.NextToken, nil
	})
}

func readNetworkManagedPrefixLists(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeManagedPrefixLists(ctx, &ec2.DescribeManagedPrefixListsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.PrefixLists == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.PrefixLists {
			v := &p.PrefixLists[i]
			fields := map[string]string{"address_family": aws.ToString(v.AddressFamily), "state": string(v.State)}
			if v.MaxEntries != nil {
				fields["max_entries"] = strconv.Itoa(int(*v.MaxEntries))
			}
			item := networkItem(c, account, aws.ToString(v.PrefixListId), aws.ToString(v.OwnerId), v.IpamPrefixListResolverTargetId != nil || aws.ToBool(v.IpamPrefixListResolverSyncEnabled), fields)
			item.VetControllers(ec2TagMap(v.Tags))
			networkActive(item, v.State == types.PrefixListStateCreateComplete || v.State == types.PrefixListStateModifyComplete || v.State == types.PrefixListStateRestoreComplete)
		}
		return p.NextToken, nil
	})
}

func readNetworkVpcEndpoints(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeVpcEndpoints(ctx, &ec2.DescribeVpcEndpointsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.VpcEndpoints == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.VpcEndpoints {
			v := &p.VpcEndpoints[i]
			owner := aws.ToString(v.OwnerId)
			if owner == account && v.RequesterManaged == nil {
				owner = ""
			}
			item := networkItem(c, account, aws.ToString(v.VpcEndpointId), owner, aws.ToBool(v.RequesterManaged), map[string]string{"state": string(v.State), "endpoint_type": string(v.VpcEndpointType)})
			item.VetControllers(ec2TagMap(v.Tags))
			networkActive(item, strings.EqualFold(string(v.State), string(types.StateAvailable)))
			if item != nil {
				networkLink(item, "vpc", "aws_vpc", aws.ToString(v.VpcId), "")
				for _, id := range v.SubnetIds {
					networkLink(item, "subnet", "aws_subnet", id, "")
				}
				for _, id := range v.RouteTableIds {
					networkLink(item, "table", "aws_route_table", id, "")
				}
				for _, g := range v.Groups {
					networkLink(item, "group", "aws_security_group", aws.ToString(g.GroupId), "")
				}
				for _, id := range v.NetworkInterfaceIds {
					networkVisibleTarget(item, "interface", "aws_network_interface", id)
				}
				dataBool(item.Config, "private_dns_enabled", v.PrivateDnsEnabled)
				inventory.SetOptional(item.Config, "ip_address_type", string(v.IpAddressType), false)
				networkEndpointService(item.Config, v, cfg.Region)
				if region := aws.ToString(v.ServiceRegion); region != "" {
					if inventory.AWSPartition(region) != inventory.AWSPartition(cfg.Region) {
						c.Status = inventory.Incomplete
					} else {
						item.Config["service_region"] = region
					}
				}
				// ServiceName does not identify the publisher. Without a
				// region, keep the opaque ID rather than assuming a local service.
				if _, suffix, ok := strings.Cut(aws.ToString(v.ServiceName), ".vpce-svc-"); ok {
					spec, _ := inventory.Lookup("aws_vpc_endpoint_service")
					id := "vpce-svc-" + suffix
					if spec.StateID.MatchString(id) {
						if region := item.Config["service_region"]; region != "" {
							item.Links = append(item.Links, inventory.Link{Relation: "service", Type: "aws_vpc_endpoint_service", ID: id, Region: region, Inferred: true})
						} else {
							item.Dependencies = append(item.Dependencies, id)
						}
					}
				}
			}
		}
		return p.NextToken, nil
	})
}

// AWS service names embed the region. Without it, the name identifies the same
// service everywhere. A private service name is an identifier, not a setting,
// and endpoints for resources or service networks have no service.
func networkEndpointService(config map[string]string, v *types.VpcEndpoint, region string) {
	name := aws.ToString(v.ServiceName)
	none := v.VpcEndpointType == types.VpcEndpointTypeResource || v.VpcEndpointType == types.VpcEndpointTypeServiceNetwork
	if strings.Contains(name, ".vpce-svc-") {
		name, none = "", true
	}
	region = cmp.Or(aws.ToString(v.ServiceRegion), region)
	inventory.SetOptional(config, "service", strings.Replace(name, "."+region+".", ".", 1), none)
}

func readNetworkVpcEndpointServiceConfigurations(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	partition := inventory.AWSPartition(cfg.Region)
	balancers, _ := inventory.Lookup("aws_lb")
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeVpcEndpointServiceConfigurations(ctx, &ec2.DescribeVpcEndpointServiceConfigurationsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.ServiceConfigurations == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.ServiceConfigurations {
			v := &p.ServiceConfigurations[i]
			fields := map[string]string{"state": string(v.ServiceState)}
			dataBool(fields, "acceptance_required", v.AcceptanceRequired)
			inventory.SetOptional(fields, "supported_ip_address_types", dataSet(v.SupportedIpAddressTypes), false)
			item := networkItem(c, account, aws.ToString(v.ServiceId), account, false, fields)
			if item == nil {
				continue
			}
			item.VetControllers(ec2TagMap(v.Tags))
			networkActive(item, strings.EqualFold(string(v.ServiceState), string(types.ServiceStateAvailable)))
			for _, group := range []struct {
				prefix string
				arns   []string
			}{{"loadbalancer/net/", v.NetworkLoadBalancerArns}, {"loadbalancer/gwy/", v.GatewayLoadBalancerArns}} {
				for _, id := range group.arns {
					lb, err := arn.Parse(id)
					if err != nil || lb.Partition != partition || lb.Region != cfg.Region || !strings.HasPrefix(lb.Resource, group.prefix) || !balancers.StateID.MatchString(id) {
						c.Status = inventory.Incomplete
						continue
					}
					item.Links = append(item.Links, inventory.Link{Relation: "load-balancer", Type: "aws_lb", ID: id, Account: lb.AccountID, Region: lb.Region})
				}
			}
		}
		return p.NextToken, nil
	})
}

func readNetworkVpcPeeringConnections(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeVpcPeeringConnections(ctx, &ec2.DescribeVpcPeeringConnectionsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.VpcPeeringConnections == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.VpcPeeringConnections {
			v := &p.VpcPeeringConnections[i]
			requester, accepter := v.RequesterVpcInfo, v.AccepterVpcInfo
			if requester == nil || accepter == nil || v.Status == nil {
				c.Status = inventory.Incomplete
				continue
			}
			item := networkItem(c, account, aws.ToString(v.VpcPeeringConnectionId), aws.ToString(requester.OwnerId), false, map[string]string{"state": string(v.Status.Code)})
			if item == nil {
				continue
			}
			item.VetControllers(ec2TagMap(v.Tags))
			networkActive(item, v.Status.Code == types.VpcPeeringConnectionStateReasonCodeActive)
			if item.Ownership == "account" && aws.ToString(requester.Region) != cfg.Region {
				item.Ownership = "unknown"
				item.Evidence = []string{"accepter-side"}
			}
			for _, side := range []struct {
				relation string
				vpc      *types.VpcPeeringConnectionVpcInfo
			}{{"requester", requester}, {"accepter", accepter}} {
				link := inventory.Link{Relation: side.relation, Type: "aws_vpc", ID: aws.ToString(side.vpc.VpcId), Account: aws.ToString(side.vpc.OwnerId), Region: aws.ToString(side.vpc.Region)}
				if link.ID == "" || !networkAccount(link.Account) || inventory.AWSPartition(link.Region) != inventory.AWSPartition(cfg.Region) {
					c.Status = inventory.Incomplete
					continue
				}
				item.Links = append(item.Links, link)
			}
		}
		return p.NextToken, nil
	})
}

func readNetworkTransitGateways(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeTransitGateways(ctx, &ec2.DescribeTransitGatewaysInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.TransitGateways == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.TransitGateways {
			v := &p.TransitGateways[i]
			fields := map[string]string{"state": string(v.State)}
			if o := v.Options; o != nil {
				dataInt(fields, "amazon_side_asn", o.AmazonSideAsn, false)
				for field, value := range map[string]string{
					"auto_accept_shared_attachments":     string(o.AutoAcceptSharedAttachments),
					"default_route_table_association":    string(o.DefaultRouteTableAssociation),
					"default_route_table_propagation":    string(o.DefaultRouteTablePropagation),
					"dns_support":                        string(o.DnsSupport),
					"security_group_referencing_support": string(o.SecurityGroupReferencingSupport),
					"vpn_ecmp_support":                   string(o.VpnEcmpSupport),
				} {
					inventory.SetOptional(fields, field, value, false)
				}
			}
			item := networkItem(c, account, aws.ToString(v.TransitGatewayId), aws.ToString(v.OwnerId), false, fields)
			item.VetControllers(ec2TagMap(v.Tags))
			networkActive(item, v.State == types.TransitGatewayStateAvailable)
			if item != nil && v.Options != nil {
				networkLink(item, "default-association", transitGatewayRouteTableResourceType, aws.ToString(v.Options.AssociationDefaultRouteTableId), aws.ToString(v.OwnerId))
				networkLink(item, "default-propagation", transitGatewayRouteTableResourceType, aws.ToString(v.Options.PropagationDefaultRouteTableId), aws.ToString(v.OwnerId))
			}
		}
		return p.NextToken, nil
	})
}

// The VPC-specific endpoint lacks the transit gateway owner. The filtered
// attachment list identifies both sides without assuming the accepter.
func readNetworkTransitGatewayAttachments(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeTransitGatewayAttachments(ctx, &ec2.DescribeTransitGatewayAttachmentsInput{NextToken: token, Filters: []types.Filter{{Name: aws.String("resource-type"), Values: []string{"vpc"}}}})
		if err != nil {
			return nil, err
		}
		if p.TransitGatewayAttachments == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.TransitGatewayAttachments {
			v := &p.TransitGatewayAttachments[i]
			if v.ResourceType != "vpc" || aws.ToString(v.ResourceId) == "" || aws.ToString(v.TransitGatewayId) == "" || !networkAccount(aws.ToString(v.ResourceOwnerId)) || !networkAccount(aws.ToString(v.TransitGatewayOwnerId)) {
				c.Status = inventory.Incomplete
				continue
			}
			item := networkItem(c, account, aws.ToString(v.TransitGatewayAttachmentId), *v.ResourceOwnerId, false, map[string]string{"state": string(v.State)})
			item.VetControllers(ec2TagMap(v.Tags))
			networkActive(item, v.State == types.TransitGatewayAttachmentStateAvailable)
			if item != nil {
				networkLink(item, "gateway", "aws_ec2_transit_gateway", *v.TransitGatewayId, *v.TransitGatewayOwnerId)
				networkLink(item, "vpc", "aws_vpc", *v.ResourceId, *v.ResourceOwnerId)
				if v.Association != nil {
					item.Config["association_state"] = string(v.Association.State)
					networkLink(item, "association", transitGatewayRouteTableResourceType, aws.ToString(v.Association.TransitGatewayRouteTableId), *v.TransitGatewayOwnerId)
				} else if *v.ResourceOwnerId == account && *v.TransitGatewayOwnerId == account {
					// Either side of a shared attachment might see less than the other.
					item.Config["association_state"] = inventory.NotSet
				}
			}
		}
		return p.NextToken, nil
	})
}

func readNetworkResourceShares(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ramSDKReader)(ram.NewFromConfig(cfg))
	for _, scope := range []ramtypes.ResourceOwner{ramtypes.ResourceOwnerSelf, ramtypes.ResourceOwnerOtherAccounts} {
		err := inventoryPages(ctx, c, func(token *string) (*string, error) {
			p, err := client.GetResourceShares(ctx, &ram.GetResourceSharesInput{ResourceOwner: scope, NextToken: token})
			if err != nil {
				return nil, err
			}
			if p.ResourceShares == nil {
				c.Status = inventory.Incomplete
			}
			for _, share := range p.ResourceShares {
				id, owner := aws.ToString(share.ResourceShareArn), aws.ToString(share.OwningAccountId)
				a, err := arn.Parse(id)
				if err != nil || a.Partition != inventory.AWSPartition(cfg.Region) || a.AccountID != owner || a.Region != cfg.Region || (owner == account) != (scope == ramtypes.ResourceOwnerSelf) {
					c.Status = inventory.Incomplete
					continue
				}
				fields := map[string]string{"state": string(share.Status), "feature_set": string(share.FeatureSet)}
				if share.AllowExternalPrincipals != nil {
					fields["allow_external_principals"] = strconv.FormatBool(*share.AllowExternalPrincipals)
				}
				item := networkItem(c, account, id, owner, share.FeatureSet != ramtypes.ResourceShareFeatureSetStandard, fields)
				networkActive(item, share.Status == ramtypes.ResourceShareStatusActive)
			}
			return p.NextToken, nil
		})
		if err != nil {
			if scope == ramtypes.ResourceOwnerOtherAccounts {
				c.Status = inventory.Incomplete
			}
			return err
		}
	}
	return nil
}

func readNetworkHostedZones(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var flags sdkFlags
	client := (*route53SDKReader)(route53.NewFromConfig(cfg, func(o *route53.Options) { o.Protocol = flags.wrap(o.Protocol) }))
	zones := map[string]bool{}
	spec, _ := inventory.Lookup("aws_route53_zone")
	return inventoryPages(ctx, c, func(marker *string) (*string, error) {
		p, err := client.ListHostedZones(ctx, &route53.ListHostedZonesInput{Marker: marker})
		if err != nil {
			// A denied parent call isn't a denial of ListResourceRecordSets.
			if c.Type == "aws_route53_record" {
				c.Status = inventory.Incomplete
			}
			return nil, err
		}
		if p.HostedZones == nil || p.IsTruncated != (aws.ToString(p.NextMarker) != "") {
			return nil, errors.New("invalid hosted zone page")
		}
		configured := 0
		for i := range p.HostedZones {
			if p.HostedZones[i].Config != nil {
				configured++
			}
		}
		for i := range p.HostedZones {
			zone := &p.HostedZones[i]
			id := strings.TrimPrefix(aws.ToString(zone.Id), "/hostedzone/")
			name := networkDNSName(zone.Name)
			if !spec.StateID.MatchString(id) || name == "" || zones[id] {
				return nil, errors.New("invalid or duplicate hosted zone")
			}
			zones[id] = true
			if c.Type == "aws_route53_record" {
				if err := networkRecordSets(ctx, client, c, id, name, zone.LinkedService != nil); err != nil {
					// IAM can scope record reads to individual hosted zones.
					c.Status = inventory.Incomplete
					if awsDenied(err) && !awsCredentialRefreshFailed(err) {
						continue
					}
					return nil, err
				}
				continue
			}
			fields := map[string]string{}
			if zone.Config != nil {
				flags.set(fields, "private", dnsschemas.HostedZoneConfig_PrivateZone, configured, zone.Config.PrivateZone)
			}
			item := networkItem(c, account, id, account, zone.LinkedService != nil, fields)
			if item != nil {
				item.Name = name
			}
		}
		return p.NextMarker, nil
	})
}

// Route 53 lists whole record sets, so an omitted policy does not apply.
// Latency regions and locations differ by design and are not compared.
func networkRecordRouting(fields map[string]string, r *dns.ResourceRecordSet) {
	policy := ""
	switch {
	case r.SetIdentifier == nil:
		policy = "simple"
	case r.Weight != nil:
		policy = "weighted"
	case r.Failover != "":
		policy = "failover"
	case r.Region != "":
		policy = "latency"
	case r.GeoLocation != nil:
		policy = "geolocation"
	case r.GeoProximityLocation != nil:
		policy = "geoproximity"
	case r.CidrRoutingConfig != nil:
		policy = "cidr"
	case aws.ToBool(r.MultiValueAnswer):
		policy = "multivalue"
	}
	inventory.SetOptional(fields, "routing_policy", policy, false)
	dataInt(fields, "weight", r.Weight, true)
	inventory.SetOptional(fields, "failover", string(r.Failover), true)
	fields["evaluate_target_health"] = inventory.NotSet
	if r.AliasTarget != nil {
		fields["evaluate_target_health"] = strconv.FormatBool(r.AliasTarget.EvaluateTargetHealth)
	}
}

func networkDNSName(name *string) string {
	return strings.ToLower(strings.TrimSuffix(aws.ToString(name), "."))
}

// Each weighted or latency record can continue at the same name and type.
// Keep the entire cursor in memory, not in snapshots or diagnostics.
func networkRecordSets(ctx context.Context, client *route53SDKReader, c *inventory.Collection, zone, name string, managed bool) error {
	type cursor struct {
		name       string
		kind       dns.RRType
		identifier string
	}
	seen := map[cursor]bool{}
	in := &route53.ListResourceRecordSetsInput{HostedZoneId: &zone}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := client.ListResourceRecordSets(ctx, in)
		if err != nil {
			if in.StartRecordName != nil {
				c.Status = inventory.Incomplete
			}
			return err
		}
		if p.ResourceRecordSets == nil {
			return errors.New("missing DNS record list")
		}
		for i := range p.ResourceRecordSets {
			r := &p.ResourceRecordSets[i]
			fqdn := networkDNSName(r.Name)
			if fqdn == "" || r.Type == "" || r.SetIdentifier != nil && *r.SetIdentifier == "" {
				return errors.New("incomplete DNS record identity")
			}
			id := zone + "/" + fqdn + "/" + string(r.Type)
			if r.SetIdentifier != nil {
				id += fmt.Sprintf("/%x", sha256.Sum256([]byte(*r.SetIdentifier)))
			}
			fields := map[string]string{"type": string(r.Type), "alias": strconv.FormatBool(r.AliasTarget != nil)}
			if r.TTL != nil {
				fields["ttl"] = strconv.FormatInt(*r.TTL, 10)
			} else if r.AliasTarget != nil {
				fields["ttl"] = inventory.NotSet // Aliases use the TTL of their target.
			}
			networkRecordRouting(fields, r)
			apex := fqdn == name && (r.Type == "NS" || r.Type == "SOA")
			// No list field establishes who controls an individual record.
			item := networkItem(c, "", id, "", managed || apex || r.TrafficPolicyInstanceId != nil, fields)
			item.Name = fqdn
			if r.Type == dns.RRTypeNs && strings.HasSuffix(fqdn, "."+name) {
				item.Evidence = append(item.Evidence, "delegation-ns")
			}
			item.Links = []inventory.Link{{Relation: "zone", Type: "aws_route53_zone", ID: zone, Region: "global"}}
		}
		next := cursor{aws.ToString(p.NextRecordName), p.NextRecordType, aws.ToString(p.NextRecordIdentifier)}
		if !p.IsTruncated {
			if next != (cursor{}) {
				return errors.New("unexpected DNS continuation")
			}
			return nil
		}
		if next.name == "" || next.kind == "" || seen[next] {
			return errors.New("invalid DNS continuation")
		}
		seen[next] = true
		in.StartRecordName = p.NextRecordName
		in.StartRecordType = p.NextRecordType
		in.StartRecordIdentifier = p.NextRecordIdentifier
	}
}
