// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

type endpointServiceReader struct {
	filters []types.Filter
	fail    error
}

func (s *endpointServiceReader) DescribeVpcEndpointServiceConfigurations(_ context.Context, input *ec2.DescribeVpcEndpointServiceConfigurationsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcEndpointServiceConfigurationsOutput, error) {
	s.filters = input.Filters
	service := types.ServiceConfiguration{
		ServiceId:               aws.String("vpce-svc-network"),
		AcceptanceRequired:      aws.Bool(false),
		NetworkLoadBalancerArns: []string{"arn:aws:elasticloadbalancing:us-west-2:123456789012:loadbalancer/net/api/1234567890abcdef"},
		ServiceState:            types.ServiceStateAvailable,
	}
	if input.NextToken != nil {
		if s.fail != nil {
			return nil, s.fail
		}
		return &ec2.DescribeVpcEndpointServiceConfigurationsOutput{ServiceConfigurations: []types.ServiceConfiguration{service}}, nil
	}
	managed, missing, ambiguous, unrelated := service, service, service, service
	managed.ServiceId, managed.ManagesVpcEndpoints = aws.String("vpce-svc-managed"), aws.Bool(true)
	missing.ServiceId, missing.AcceptanceRequired = aws.String("vpce-svc-missing"), nil
	ambiguous.ServiceId, ambiguous.GatewayLoadBalancerArns = aws.String("vpce-svc-both"), []string{"gateway"}
	unrelated.ServiceId = aws.String("vpce-svc-unrelated")
	return &ec2.DescribeVpcEndpointServiceConfigurationsOutput{
		NextToken:             aws.String("network"),
		ServiceConfigurations: []types.ServiceConfiguration{managed, missing, ambiguous, unrelated},
	}, nil
}

func TestVPCEndpointServiceScopedDiscovery(t *testing.T) {
	var g VpcEndpointServiceGenerator
	if err := g.ParseFilters([]string{"aws_vpc_endpoint_service=vpce-svc-network:vpce-svc-managed:vpce-svc-missing:vpce-svc-both"}); err != nil {
		t.Fatal(err)
	}
	reader := &endpointServiceReader{}
	if err := g.loadEndpointServices(reader); err != nil {
		t.Fatal(err)
	}
	want := []string{"vpce-svc-both", "vpce-svc-managed", "vpce-svc-missing", "vpce-svc-network"}
	if len(reader.filters) != 1 || aws.ToString(reader.filters[0].Name) != "service-id" || !slices.Equal(reader.filters[0].Values, want) {
		t.Fatalf("wrong EC2 service scope: %v", reader.filters)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "vpce-svc-network" {
		t.Fatalf("expected only the available, selected network endpoint service: %v", g.Resources)
	}
}

func TestVPCEndpointServiceLaterPageDenied(t *testing.T) {
	var g VpcEndpointServiceGenerator
	denied := errors.New("unauthorized operation")
	if err := g.loadEndpointServices(&endpointServiceReader{fail: denied}); !errors.Is(err, denied) {
		t.Fatalf("expected second page denial, got %v", err)
	}
}
