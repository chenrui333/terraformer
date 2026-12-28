// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var EniAllowEmptyValues = []string{"tags."}

type EniGenerator struct {
	AWSService
}

func (g *EniGenerator) addInterfaces(interfaces []types.NetworkInterface) error {
	for _, eni := range interfaces {
		// NAT gateways, load balancers and other services create interfaces in
		// the caller's account, and change or delete them on their own.
		if aws.ToBool(eni.RequesterManaged) || eni.Operator != nil && aws.ToBool(eni.Operator.Managed) {
			if err := g.skipResource(importreport.ReasonProviderManaged, "network_interface", StringValue(eni.NetworkInterfaceId), "an AWS service manages this interface"); err != nil {
				return err
			}
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			StringValue(eni.NetworkInterfaceId),
			StringValue(eni.NetworkInterfaceId),
			"aws_network_interface",
			"aws",
			EniAllowEmptyValues,
		))
	}
	return nil
}

// Generate TerraformResources from AWS API,
// from each ENI creates 1 TerraformResource.
func (g *EniGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	p := ec2.NewDescribeNetworkInterfacesPaginator(svc, &ec2.DescribeNetworkInterfacesInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, e := p.NextPage(context.TODO())
		if e != nil {
			return e
		}
		if err := seen.check("DescribeNetworkInterfaces", page.NextToken, false); err != nil {
			return err
		}
		if err := g.addInterfaces(page.NetworkInterfaces); err != nil {
			return err
		}
	}
	return nil
}

func (g *EniGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "aws_network_interface" {
			continue
		}
		if _, hasAttachment := r.Item["attachment"]; hasAttachment {
			if attInstance, hasAttachment := r.InstanceState.Attributes["attachment.0.instance"]; !hasAttachment || attInstance == "" {
				delete(r.Item, "attachment")
			}
		}
	}
	return nil
}
