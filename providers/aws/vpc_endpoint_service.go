// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"maps"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

type VpcEndpointServiceGenerator struct {
	AWSService
}

func (g *VpcEndpointServiceGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	return g.loadEndpointServices((*ec2SDKReader)(ec2.NewFromConfig(config)))
}

func (g *VpcEndpointServiceGenerator) loadEndpointServices(svc ec2.DescribeVpcEndpointServiceConfigurationsAPIClient) error {
	// Unlike DescribeVpcEndpointServices, this only lists services we provide.
	input := &ec2.DescribeVpcEndpointServiceConfigurationsInput{}
	ids := awsTypedIDFilterValues(g.Filter, "vpc_endpoint_service")
	if len(ids) > 0 && len(ids) <= 200 {
		input.Filters = []types.Filter{{Name: aws.String("service-id"), Values: slices.Sorted(maps.Keys(ids))}}
	}
	seen := awsPageTokens{}
	pages := ec2.NewDescribeVpcEndpointServiceConfigurationsPaginator(svc, input)
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeVpcEndpointServiceConfigurations", page.NextToken, false); err != nil {
			return err
		}
		for _, service := range page.ServiceConfigurations {
			id := StringValue(service.ServiceId)
			if id == "" || !awsIDFilterAllows(ids, id) || !vpcEndpointServiceImportable(service) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, id, "aws_vpc_endpoint_service", "aws", VpcEndpointAllowEmptyValues))
		}
	}
	return nil
}

func vpcEndpointServiceImportable(service types.ServiceConfiguration) bool {
	if service.ServiceState != types.ServiceStateAvailable || service.AcceptanceRequired == nil || aws.ToBool(service.ManagesVpcEndpoints) {
		return false
	}
	// The provider requires one load balancer family and reads the permission
	// list into allowed_principals. Do not also emit separate principal grants.
	return (len(service.NetworkLoadBalancerArns) > 0) != (len(service.GatewayLoadBalancerArns) > 0)
}
