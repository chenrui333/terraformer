// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/chenrui333/terraformer/terraformutils"
)

var NaclAllowEmptyValues = []string{"tags."}

type NaclGenerator struct {
	AWSService
}

func (g NaclGenerator) createResources(nacls *ec2.DescribeNetworkAclsOutput, account string) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, nacl := range nacls.NetworkAcls {
		id := StringValue(nacl.NetworkAclId)
		if id == "" || StringValue(nacl.OwnerId) != account {
			g.countForeign("network_acl", id)
			continue
		}
		resourceType := "aws_network_acl"
		attributes := map[string]string{}
		if nacl.IsDefault != nil && *nacl.IsDefault {
			resourceType = "aws_default_network_acl"
			// Only the importer sets this required argument, not a read.
			attributes["default_network_acl_id"] = id
		}
		resources = append(resources, terraformutils.NewResource(
			id, id, resourceType, "aws", attributes, NaclAllowEmptyValues, map[string]interface{}{}))
	}
	return resources
}

// Generate TerraformResources from AWS API,
// from each network ACL create 1 TerraformResource.
// Need NetworkAclId as ID for terraform resource
func (g *NaclGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	account, err := g.getAccountNumber(config)
	if err != nil {
		return err
	}
	if StringValue(account) == "" {
		return errors.New("missing account ID for network ACL discovery")
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	seen := awsPageTokens{}
	p := ec2.NewDescribeNetworkAclsPaginator(svc, &ec2.DescribeNetworkAclsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeNetworkAcls", page.NextToken, false); err != nil {
			return err
		}
		g.Resources = append(g.Resources, g.createResources(page, *account)...)
	}
	return nil
}

func (g *NaclGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		if resource.InstanceInfo.Type != "aws_network_acl" {
			continue
		}
		// These rules are attributes holding complete objects, not blocks.
		// Restore the optional fields omitted by flatmap conversion.
		for _, direction := range []string{"egress", "ingress"} {
			rules, _ := resource.Item[direction].([]interface{})
			for _, rule := range rules {
				fields, ok := rule.(map[string]interface{})
				if !ok {
					continue
				}
				for _, name := range []string{"cidr_block", "icmp_code", "icmp_type", "ipv6_cidr_block"} {
					if _, ok := fields[name]; !ok {
						fields[name] = nil
					}
				}
			}
		}
	}
	return nil
}
