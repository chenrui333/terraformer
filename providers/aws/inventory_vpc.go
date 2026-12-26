// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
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
			item := addObservation(c, account, aws.ToString(v.VpcId), "", aws.ToString(v.OwnerId), aws.ToBool(v.IsDefault), map[string]string{"cidr": aws.ToString(v.CidrBlock), "tenancy": string(v.InstanceTenancy)})
			item.VetControllers(ec2TagMap(v.Tags))
			if item != nil && item.Ownership == "account" && v.IsDefault == nil {
				item.Ownership = "unknown"
				item.Evidence = []string{"default-status-unknown"}
			}
		}
		return p.NextToken, nil
	})
}
