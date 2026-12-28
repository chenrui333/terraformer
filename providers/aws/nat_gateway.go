// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var ngwAllowEmptyValues = []string{"tags."}

type NatGatewayGenerator struct {
	AWSService
}

func (g *NatGatewayGenerator) createResources(ngws *ec2.DescribeNatGatewaysOutput) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, ngw := range ngws.NatGateways {
		// EC2 removes failed gateways by itself.
		switch ngw.State {
		case types.NatGatewayStateDeleted, types.NatGatewayStateDeleting, types.NatGatewayStateFailed:
			g.countKept(importreport.ReasonDeleted, "nat_gateway", StringValue(ngw.NatGatewayId))
			continue
		}
		resource := terraformutils.NewSimpleResource(
			StringValue(ngw.NatGatewayId),
			StringValue(ngw.NatGatewayId),
			"aws_nat_gateway",
			"aws",
			ngwAllowEmptyValues,
		)
		// The count conflicts with the addresses, and public gateways reject it.
		resource.IgnoreKeys = append(resource.IgnoreKeys, "^secondary_private_ip_address_count$")
		// A subnet already determines the VPC. Only regional gateways select one.
		if ngw.AvailabilityMode != types.AvailabilityModeRegional {
			resource.IgnoreKeys = append(resource.IgnoreKeys, "^vpc_id$")
		} else {
			// Refresh leaves these zonal sets untouched. As null they plan an
			// update to unknown values forever, unlike the empty sets of a create.
			resource.InstanceState.Attributes["secondary_allocation_ids.#"] = "0"
			resource.InstanceState.Attributes["secondary_private_ip_addresses.#"] = "0"
		}
		resources = append(resources, resource)
	}

	return resources
}

// Generate TerraformResources from AWS API,
// create terraform resource for each NAT Gateways
func (g *NatGatewayGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	seen := awsPageTokens{}
	p := ec2.NewDescribeNatGatewaysPaginator(svc, &ec2.DescribeNatGatewaysInput{
		Filter: []types.Filter{
			{
				Name:   aws.String("state"),
				Values: []string{"available", "pending"},
			},
		},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeNatGateways", page.NextToken, false); err != nil {
			return err
		}
		g.Resources = append(g.Resources, g.createResources(page)...)
	}
	return nil
}

func (g *NatGatewayGenerator) PostConvertHook() error {
	for i := range g.Resources {
		if err := normalizeAWSResourceTimeouts(&g.Resources[i]); err != nil {
			return fmt.Errorf("normalize NAT gateway timeouts: %w", err)
		}
	}
	return nil
}
