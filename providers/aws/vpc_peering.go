// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var peeringAllowEmptyValues = []string{"tags."}

type VpcPeeringConnectionGenerator struct {
	AWSService
}

func (g *VpcPeeringConnectionGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	account, err := g.getAccountNumber(config)
	if err != nil {
		return err
	}
	if aws.ToString(account) == "" {
		return errors.New("missing account ID for VPC peering discovery")
	}
	return g.loadPeerings((*ec2SDKReader)(ec2.NewFromConfig(config)), *account, config.Region)
}

func (g *VpcPeeringConnectionGenerator) loadPeerings(svc *ec2SDKReader, account, region string) error {
	ids := awsLookupValues(g.Filter, "vpc_peering_connection", "id")
	if ids != nil && len(ids) == 0 {
		return nil
	}
	seen := awsPageTokens{}
	pages := ec2.NewDescribeVpcPeeringConnectionsPaginator(svc, &ec2.DescribeVpcPeeringConnectionsInput{
		VpcPeeringConnectionIds: slices.Sorted(maps.Keys(ids)),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeVpcPeeringConnections", page.NextToken, false); err != nil {
			return err
		}
		for _, connection := range page.VpcPeeringConnections {
			id := aws.ToString(connection.VpcPeeringConnectionId)
			if id == "" || !awsIDFilterAllows(ids, id) {
				continue
			}
			if connection.Status == nil || connection.Status.Code != types.VpcPeeringConnectionStateReasonCodeActive {
				reason := importreport.ReasonDeleted
				if connection.Status != nil {
					switch connection.Status.Code {
					case types.VpcPeeringConnectionStateReasonCodeInitiatingRequest, types.VpcPeeringConnectionStateReasonCodePendingAcceptance,
						types.VpcPeeringConnectionStateReasonCodeProvisioning, types.VpcPeeringConnectionStateReasonCodeFailed:
						reason = importreport.ReasonNotReady
					}
				}
				if err := g.skipResource(reason, "vpc_peering_connection", id, "only active peerings can be imported"); err != nil {
					return err
				}
				continue
			}
			// Both regions can see a cross-region connection, even within one account.
			from, to := connection.RequesterVpcInfo, connection.AccepterVpcInfo
			if from == nil || to == nil || aws.ToString(from.OwnerId) != account || aws.ToString(from.Region) != region ||
				aws.ToString(from.VpcId) == "" || aws.ToString(to.VpcId) == "" || aws.ToString(to.OwnerId) == "" || aws.ToString(to.Region) == "" {
				continue
			}
			resource := terraformutils.NewSimpleResource(id, id, "aws_vpc_peering_connection", "aws", peeringAllowEmptyValues)
			if aws.ToString(to.OwnerId) != account || aws.ToString(to.Region) != region {
				// EC2 may return both sets of options, but the requester's
				// provider cannot update the other account or region.
				resource.IgnoreKeys = append(resource.IgnoreKeys, `^accepter\.`)
			}
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

func (g *VpcPeeringConnectionGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
