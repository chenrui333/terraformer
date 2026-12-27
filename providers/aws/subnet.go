// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/chenrui333/terraformer/terraformutils"
)

var SubnetAllowEmptyValues = []string{"tags."}

type SubnetGenerator struct {
	AWSService
}

func (g SubnetGenerator) createResources(subnets *ec2.DescribeSubnetsOutput, account string) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, subnet := range subnets.Subnets {
		// EC2 also lists subnets shared by other accounts, which only the owner can manage.
		if StringValue(subnet.OwnerId) != account {
			g.countForeign("subnet", StringValue(subnet.SubnetId))
			continue
		}
		resource := terraformutils.NewSimpleResource(
			StringValue(subnet.SubnetId),
			StringValue(subnet.SubnetId),
			"aws_subnet",
			"aws",
			SubnetAllowEmptyValues,
		)
		// The provider accepts either the zone name or its ID, not both.
		resource.IgnoreKeys = append(resource.IgnoreKeys, "^availability_zone_id$")
		resources = append(resources, resource)
	}
	return resources
}

// Generate TerraformResources from AWS API,
// from each subnet create 1 TerraformResource.
// Need SubnetId as ID for terraform resource
func (g *SubnetGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	account, err := g.getAccountNumber(config)
	if err != nil {
		return err
	}
	if StringValue(account) == "" {
		return errors.New("missing account ID for subnet discovery")
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	seen := awsPageTokens{}
	p := ec2.NewDescribeSubnetsPaginator(svc, &ec2.DescribeSubnetsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeSubnets", page.NextToken, false); err != nil {
			return err
		}
		g.Resources = append(g.Resources, g.createResources(page, *account)...)
	}
	return nil
}

func (g *SubnetGenerator) PostConvertHook() error {
	for i, resource := range g.Resources {
		if err := normalizeAWSResourceTimeouts(&g.Resources[i]); err != nil {
			return fmt.Errorf("normalize subnet timeouts: %w", err)
		}
		// Device indexes start at one. Refresh flattens an unset index to zero.
		if resource.Item["enable_lni_at_device_index"] == "0" {
			delete(resource.Item, "enable_lni_at_device_index")
		}
		// EC2 reports false for every subnet, but the provider accepts the
		// setting only together with an Outpost and its customer-owned pool.
		if resource.InstanceState.Attributes["customer_owned_ipv4_pool"] == "" {
			delete(resource.Item, "map_customer_owned_ip_on_launch")
		}
	}
	return nil
}
