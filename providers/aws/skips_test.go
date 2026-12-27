// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Reports name full Terraform types, whatever name the caller uses.
func TestUnreadyObjectsHaveFullTypes(t *testing.T) {
	s, skips := &AWSService{}, &importreport.Skips{}
	s.CollectSkips(skips)
	s.countUnready(false, "sample_thing", "a", importreport.ReasonDeleted)
	s.countUnready(false, "aws_sample_thing", "b", importreport.ReasonDeleted)
	s.countUnready(false, "aws_sample_thing", "", importreport.ReasonDeleted)
	s.countUnready(true, "aws_sample_thing", "c", importreport.ReasonDeleted)
	checkSkips(t, skips, importreport.Skip{Reason: importreport.ReasonDeleted, Type: "aws_sample_thing", Objects: 2})
}

// A participant of a shared VPC sees what only the owner can manage.
func TestSharedNetworksAreNotSilent(t *testing.T) {
	const account, other = "111111111111", "222222222222"
	owners := []string{account, other}
	want := func(kind string) []importreport.Skip {
		return []importreport.Skip{{Reason: importreport.ReasonOwnership, Type: kind, Objects: 1}}
	}
	check := func(kind string, collect func(*importreport.Skips) int) {
		skips := &importreport.Skips{}
		if n := collect(skips); n != 1 || !slices.Equal(skips.All(), want(kind)) {
			t.Errorf("%s: %d resources, counted %v", kind, n, skips.All())
		}
	}
	check("aws_subnet", func(skips *importreport.Skips) int {
		out := &ec2.DescribeSubnetsOutput{}
		for _, owner := range owners {
			out.Subnets = append(out.Subnets, types.Subnet{SubnetId: aws.String("subnet-" + owner), OwnerId: &owner})
		}
		g := SubnetGenerator{}
		g.CollectSkips(skips)
		return len(g.createResources(out, account))
	})
	check("aws_network_acl", func(skips *importreport.Skips) int {
		out := &ec2.DescribeNetworkAclsOutput{}
		for _, owner := range owners {
			out.NetworkAcls = append(out.NetworkAcls, types.NetworkAcl{NetworkAclId: aws.String("acl-" + owner), OwnerId: &owner})
		}
		g := NaclGenerator{}
		g.CollectSkips(skips)
		return len(g.createResources(out, account))
	})
	check("aws_internet_gateway", func(skips *importreport.Skips) int {
		out := &ec2.DescribeInternetGatewaysOutput{}
		for _, owner := range owners {
			out.InternetGateways = append(out.InternetGateways, types.InternetGateway{InternetGatewayId: aws.String("igw-" + owner), OwnerId: &owner})
		}
		g := &IgwGenerator{}
		g.CollectSkips(skips)
		return len(g.createResources(out, account))
	})
}
