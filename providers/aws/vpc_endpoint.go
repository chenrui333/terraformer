// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var VpcEndpointAllowEmptyValues = []string{"tags."}

type VpcEndpointGenerator struct {
	AWSService
}

func (g *VpcEndpointGenerator) createResources(vpceps *ec2.DescribeVpcEndpointsOutput) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, vpcEndpoint := range vpceps.VpcEndpoints {
		// EC2 also returns lower-case states. Service-managed endpoints belong
		// to the requesting service, not to an independent aws_vpc_endpoint.
		if !strings.EqualFold(string(vpcEndpoint.State), string(types.StateAvailable)) ||
			(vpcEndpoint.RequesterManaged != nil && *vpcEndpoint.RequesterManaged) || StringValue(vpcEndpoint.VpcEndpointId) == "" {
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			StringValue(vpcEndpoint.VpcEndpointId),
			StringValue(vpcEndpoint.VpcEndpointId),
			"aws_vpc_endpoint",
			"aws",
			VpcEndpointAllowEmptyValues,
		))
	}
	return resources
}

// Generate TerraformResources from AWS API,
// from each vpc endpoint create 1 TerraformResource.
// Need VpcEndpointId as ID for terraform resource
func (g *VpcEndpointGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	p := ec2.NewDescribeVpcEndpointsPaginator(svc, &ec2.DescribeVpcEndpointsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, g.createResources(page)...)
	}
	return nil
}

func (g *VpcEndpointGenerator) PostConvertHook() error {
	// Policies use ${...} for their own variables.
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
