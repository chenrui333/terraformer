// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory(dhcpKind, "ec2:DescribeDhcpOptions", readDHCPOptions)
	registerInventory(bindingKind, "ec2:DescribeVpcs", readDHCPAssociations)
}

const amazonDNS = "AmazonProvidedDNS"

func dhcpOptionSets(ctx context.Context, cfg aws.Config, c *inventory.Collection, visit func(*types.DhcpOptions)) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeDhcpOptions(ctx, &ec2.DescribeDhcpOptionsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.DhcpOptions == nil {
			c.Status = inventory.Incomplete
		}
		for i := range p.DhcpOptions {
			visit(&p.DhcpOptions[i])
		}
		return p.NextToken, nil
	})
}

func readDHCPOptions(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	return dhcpOptionSets(ctx, cfg, c, func(v *types.DhcpOptions) {
		item := networkItem(c, account, aws.ToString(v.DhcpOptionsId), aws.ToString(v.OwnerId), false, dhcpFields(v.DhcpConfigurations))
		item.VetControllers(ec2TagMap(v.Tags))
		dhcpClaim(item, v.DhcpConfigurations, cfg.Region)
	})
}

// EC2 returns every configured option, so a missing one is not set. Server
// addresses are counted, never copied.
func dhcpFields(config []types.DhcpConfiguration) map[string]string {
	fields := map[string]string{}
	if config == nil {
		return fields
	}
	spec, _ := inventory.Lookup(dhcpKind)
	for _, field := range spec.Fields {
		fields[field] = inventory.NotSet
	}
	for _, option := range config {
		values := make([]string, len(option.Values))
		for i, v := range option.Values {
			values[i] = aws.ToString(v.Value)
		}
		readable := len(values) != 0 && !slices.Contains(values, "")
		record := func(field, value string, known bool) {
			delete(fields, field)
			if known {
				fields[field] = value
			}
		}
		one := func(field string) { record(field, strings.Join(values, ""), readable && len(values) == 1) }
		count := func(field string) { record(field, strconv.Itoa(len(values)), readable) }
		switch aws.ToString(option.Key) {
		case "domain-name":
			one("domain_name")
		case "domain-name-servers":
			count("domain_name_server_count")
			record("amazon_provided_dns", strconv.FormatBool(slices.Contains(values, amazonDNS)), readable)
		case "ntp-servers":
			count("ntp_server_count")
		case "netbios-name-servers":
			count("netbios_name_server_count")
		case "netbios-node-type":
			one("netbios_node_type")
		case "ipv6-address-preferred-lease-time":
			one("ipv6_address_preferred_lease_time")
		}
	}
	return fields
}

// EC2 does not label the default set. Apply the importer's test before
// claiming a set or its binding for the caller. An exact match of the Region's
// default is AWS's; anything else that looks like a default is undecided.
func dhcpClaim(item *inventory.Resource, config []types.DhcpConfiguration, region string) {
	if item == nil || item.Ownership != "account" || customDHCP(config, region) {
		return
	}
	if defaultDHCP(config, region) {
		item.Ownership, item.Evidence = "external", []string{"provider-managed"}
		return
	}
	item.Ownership, item.Evidence = "unknown", []string{"default-status-unknown"}
}

// defaultDHCP reports whether a set has exactly the values of the Region's
// default set.
func defaultDHCP(config []types.DhcpConfiguration, region string) bool {
	domain := region + ".compute.internal"
	if region == "us-east-1" {
		domain = "ec2.internal"
	}
	fields := dhcpFields(config)
	return len(config) == 2 && fields["domain_name"] == domain && fields["amazon_provided_dns"] == "true"
}

func readDHCPAssociations(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	var vpcs []types.Vpc
	vpcErr := inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Vpcs == nil {
			return nil, errors.New("missing VPC list")
		}
		for i := range p.Vpcs {
			// EC2 reports "default" for a VPC without any options set.
			if aws.ToString(p.Vpcs[i].DhcpOptionsId) != "default" {
				vpcs = append(vpcs, p.Vpcs[i])
			}
		}
		return p.NextToken, nil
	})
	if len(vpcs) == 0 {
		return vpcErr
	}
	sets := map[string]*types.DhcpOptions{}
	setsErr := dhcpOptionSets(ctx, cfg, c, func(v *types.DhcpOptions) { sets[aws.ToString(v.DhcpOptionsId)] = v })
	for i := range vpcs {
		v := &vpcs[i]
		vpc, options, owner := aws.ToString(v.VpcId), aws.ToString(v.DhcpOptionsId), aws.ToString(v.OwnerId)
		item := networkItem(c, account, options+"-"+vpc, owner, false, nil)
		if item == nil {
			continue
		}
		var set types.DhcpOptions
		if found := sets[options]; found != nil {
			set = *found
		} else if owner == account {
			c.Status = inventory.Incomplete
		}
		dhcpClaim(item, set.DhcpConfigurations, cfg.Region)
		networkActive(item, v.State == types.VpcStateAvailable)
		networkLink(item, "vpc", "aws_vpc", vpc, owner)
		networkLink(item, "options", dhcpKind, options, aws.ToString(set.OwnerId))
	}
	// The bindings remain visible, so either failure means partial coverage.
	return errors.Join(vpcErr, setsErr)
}
