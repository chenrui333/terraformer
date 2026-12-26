// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() { registerInventory("aws_vpc", "ec2:DescribeVpcs", readVPCs) }

func readVPCs(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Vpcs == nil {
			return nil, errors.New("missing VPC list")
		}
		for _, v := range p.Vpcs {
			config := map[string]string{"cidr": aws.ToString(v.CidrBlock), "tenancy": string(v.InstanceTenancy)}
			vpcSecondaryCIDRs(config, &v)
			item := addObservation(c, account, aws.ToString(v.VpcId), "", aws.ToString(v.OwnerId), aws.ToBool(v.IsDefault), config)
			item.VetControllers(ec2TagMap(v.Tags))
			if item != nil && item.Ownership == "account" && v.IsDefault == nil {
				item.Ownership = "unknown"
				item.Evidence = []string{"default-status-unknown"}
			}
		}
		return p.NextToken, nil
	})
}

// The association set includes the primary range, so an empty list of others
// is an observation. IPv6 ranges are assigned per VPC and are not compared.
func vpcSecondaryCIDRs(config map[string]string, v *ec2types.Vpc) {
	if len(v.CidrBlockAssociationSet) == 0 {
		return
	}
	var ranges []string
	for _, a := range v.CidrBlockAssociationSet {
		if a.CidrBlockState == nil {
			return
		}
		if cidr := aws.ToString(a.CidrBlock); a.CidrBlockState.State == ec2types.VpcCidrBlockStateCodeAssociated && cidr != aws.ToString(v.CidrBlock) {
			ranges = append(ranges, cidr)
		}
	}
	inventory.SetOptional(config, "secondary_cidrs", dataSet(ranges), len(ranges) == 0)
}

// Rules are separate inventory types. These totals expose a missing rule or
// an open group without copying ranges, and do not establish equal rules.
func securityGroupFields(v *ec2types.SecurityGroup) map[string]string {
	config := make(map[string]string, 3)
	count := func(field string, permissions []ec2types.IpPermission) {
		if permissions == nil {
			return
		}
		n := 0
		for i := range permissions {
			p := &permissions[i]
			n += len(p.IpRanges) + len(p.Ipv6Ranges) + len(p.PrefixListIds) + len(p.UserIdGroupPairs)
		}
		config[field] = strconv.Itoa(n)
	}
	count("ingress_rule_count", v.IpPermissions)
	count("egress_rule_count", v.IpPermissionsEgress)
	if v.IpPermissions != nil {
		config["public_ingress"] = strconv.FormatBool(slices.ContainsFunc(v.IpPermissions, func(p ec2types.IpPermission) bool {
			return slices.ContainsFunc(p.IpRanges, func(r ec2types.IpRange) bool { return aws.ToString(r.CidrIp) == "0.0.0.0/0" }) ||
				slices.ContainsFunc(p.Ipv6Ranges, func(r ec2types.Ipv6Range) bool { return aws.ToString(r.CidrIpv6) == "::/0" })
		}))
	}
	return config
}
