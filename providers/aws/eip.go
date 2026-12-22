// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var eipAllowEmptyValues = []string{"tags."}

type ElasticIPGenerator struct {
	AWSService
}

func (g *ElasticIPGenerator) createElasticIpsResources(svc *ec2SDKReader) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	addresses, err := svc.DescribeAddresses(context.TODO(), &ec2.DescribeAddressesInput{})

	if err != nil {
		return nil, fmt.Errorf("describe elastic IP addresses: %w", err)
	}

	serviceInterfaces := map[string]bool{}
	if slices.ContainsFunc(addresses.Addresses, func(address types.Address) bool {
		return address.NetworkInterfaceId != nil && StringValue(address.InstanceId) == ""
	}) {
		if serviceInterfaces, err = requesterManagedInterfaces(svc); err != nil {
			return nil, err
		}
	}
	for _, eip := range addresses.Addresses {
		if resource, ok := newElasticIPResource(eip, serviceInterfaces); ok {
			resources = append(resources, resource)
		}
	}

	return resources, nil
}

func newElasticIPResource(eip types.Address, serviceInterfaces map[string]bool) (terraformutils.Resource, bool) {
	allocationID := StringValue(eip.AllocationId)
	// Load balancers, regional NAT gateways and other services release their own addresses.
	if allocationID == "" || eip.ServiceManaged != "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewSimpleResource(allocationID, allocationID, "aws_eip", "aws", eipAllowEmptyValues)
	// An instance binding implies its interface. A NAT gateway or load balancer
	// owns the binding to its interface through allocation_id.
	if StringValue(eip.InstanceId) != "" || serviceInterfaces[StringValue(eip.NetworkInterfaceId)] {
		resource.IgnoreKeys = append(resource.IgnoreKeys, "^network_interface$")
	}
	return resource, true
}

func requesterManagedInterfaces(svc *ec2SDKReader) (map[string]bool, error) {
	interfaces := map[string]bool{}
	seen := awsPageTokens{}
	p := ec2.NewDescribeNetworkInterfacesPaginator(svc, &ec2.DescribeNetworkInterfacesInput{
		Filters: []types.Filter{{Name: aws.String("requester-managed"), Values: []string{"true"}}},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, fmt.Errorf("describe service-managed network interfaces: %w", err)
		}
		if err := seen.check("DescribeNetworkInterfaces", page.NextToken, false); err != nil {
			return nil, err
		}
		for _, networkInterface := range page.NetworkInterfaces {
			interfaces[StringValue(networkInterface.NetworkInterfaceId)] = true
		}
	}
	return interfaces, nil
}

// Generate TerraformResources from AWS API,
// create terraform resource for each elastic IPs
func (g *ElasticIPGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))

	resources, err := g.createElasticIpsResources(svc)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}
