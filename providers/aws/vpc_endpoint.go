// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"log"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var VpcEndpointAllowEmptyValues = []string{"tags."}

type VpcEndpointGenerator struct {
	AWSService
}

func (g *VpcEndpointGenerator) createResources(vpceps *ec2.DescribeVpcEndpointsOutput) []terraformutils.Resource {
	var resources []terraformutils.Resource
	selected := awsTypedIDFilterValues(g.Filter, "vpc_endpoint")
	for _, vpcEndpoint := range vpceps.VpcEndpoints {
		id, state := StringValue(vpcEndpoint.VpcEndpointId), string(vpcEndpoint.State)
		// Service-managed endpoints belong to the requesting service, not to
		// an independent aws_vpc_endpoint.
		if id == "" {
			continue
		}
		if vpcEndpoint.RequesterManaged != nil && *vpcEndpoint.RequesterManaged {
			g.CountSkipped(importreport.ReasonProviderManaged, "aws_vpc_endpoint", id)
			continue
		}
		// EC2 also returns lower-case states.
		if !strings.EqualFold(state, string(types.StateAvailable)) {
			// A rejected or expired endpoint still exists until its owner deletes it.
			reason := importreport.ReasonNotReady
			if strings.HasPrefix(strings.ToLower(state), "delet") {
				reason = importreport.ReasonDeleted
			}
			if reason == importreport.ReasonNotReady && awsIDFilterAllows(selected, id) {
				log.Printf("Skipping VPC endpoint %s: its state is %s, not available", id, state)
			}
			g.CountSkipped(reason, "aws_vpc_endpoint", id)
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			id,
			id,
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
	seen := awsPageTokens{}
	p := ec2.NewDescribeVpcEndpointsPaginator(svc, &ec2.DescribeVpcEndpointsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeVpcEndpoints", page.NextToken, false); err != nil {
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
