// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"

	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
)

var IgwAllowEmptyValues = []string{"tags."}

type IgwGenerator struct {
	AWSService
}

// Generate TerraformResources from AWS API,
// from each Internet gateway create 1 TerraformResource.
// Need InternetGatewayId as ID for terraform resource
func (g *IgwGenerator) createResources(igws *ec2.DescribeInternetGatewaysOutput, account string) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, internetGateway := range igws.InternetGateways {
		// Participants of a shared VPC also see the gateway of its owner.
		if StringValue(internetGateway.OwnerId) != account {
			g.countForeign("internet_gateway", StringValue(internetGateway.InternetGatewayId))
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			StringValue(internetGateway.InternetGatewayId),
			StringValue(internetGateway.InternetGatewayId),
			"aws_internet_gateway",
			"aws",
			IgwAllowEmptyValues,
		))
	}
	return resources
}

func (g *IgwGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	account, err := g.getAccountNumber(config)
	if err != nil {
		return err
	}
	if StringValue(account) == "" {
		return errors.New("missing account ID for internet gateway discovery")
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	seen := awsPageTokens{}
	p := ec2.NewDescribeInternetGatewaysPaginator(svc, &ec2.DescribeInternetGatewaysInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeInternetGateways", page.NextToken, false); err != nil {
			return err
		}
		g.Resources = append(g.Resources, g.createResources(page, *account)...)
	}
	return nil
}
