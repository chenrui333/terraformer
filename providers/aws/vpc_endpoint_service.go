// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type VpcEndpointServiceGenerator struct {
	AWSService
}

const (
	endpointServiceKind      = "vpc_endpoint_service"
	endpointNotificationKind = "vpc_endpoint_connection_notification"
)

func (g *VpcEndpointServiceGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	family := []string{endpointServiceKind, endpointNotificationKind}
	if selectsAWSResource(g.Filter, family, endpointServiceKind) {
		if err := g.loadEndpointServices(svc); err != nil {
			return err
		}
	}
	if !selectsAWSResource(g.Filter, family, endpointNotificationKind) {
		return nil
	}
	return g.loadEndpointNotifications(svc, func() (string, error) {
		account, err := g.getAccountNumber(config)
		if err == nil && aws.ToString(account) == "" {
			err = errors.New("missing account ID for VPC endpoint notification discovery")
		}
		return aws.ToString(account), err
	})
}

func (g *VpcEndpointServiceGenerator) loadEndpointServices(svc ec2.DescribeVpcEndpointServiceConfigurationsAPIClient) error {
	ids := awsTypedIDFilterValues(g.Filter, endpointServiceKind)
	return ownEndpointServices(svc, ids, func(service *types.ServiceConfiguration) {
		id := StringValue(service.ServiceId)
		g.countUnready(aws.ToBool(service.ManagesVpcEndpoints) || service.ServiceState == types.ServiceStateAvailable, "aws_vpc_endpoint_service", id, awsStateReason(string(service.ServiceState)))
		if id == "" || !awsIDFilterAllows(ids, id) || !vpcEndpointServiceImportable(*service) {
			return
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, id, "aws_vpc_endpoint_service", "aws", VpcEndpointAllowEmptyValues))
	})
}

// EC2 returns no owner for a notification. Join each one to a service that we
// provide or to our own endpoint. The topic can belong to anyone.
func (g *VpcEndpointServiceGenerator) loadEndpointNotifications(svc *ec2SDKReader, account func() (string, error)) error {
	ids := awsTypedIDFilterValues(g.Filter, endpointNotificationKind)
	var found []types.ConnectionNotification
	services, endpoints := map[string]bool{}, map[string]bool{}
	seen := awsPageTokens{}
	pages := ec2.NewDescribeVpcEndpointConnectionNotificationsPaginator(svc, &ec2.DescribeVpcEndpointConnectionNotificationsInput{Filters: endpointIDFilter("connection-notification-id", ids)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.TODO())
		if err != nil {
			return awsDiscoveryError("VPC endpoint connection notifications (ec2:DescribeVpcEndpointConnectionNotifications)", err)
		}
		if err := seen.check("DescribeVpcEndpointConnectionNotifications", page.NextToken, false); err != nil {
			return err
		}
		for _, n := range page.ConnectionNotificationSet {
			id, service, endpoint := StringValue(n.ConnectionNotificationId), StringValue(n.ServiceId), StringValue(n.VpcEndpointId)
			if id == "" || !awsIDFilterAllows(ids, id) {
				continue
			}
			// The provider requires exactly one parent, a topic and events.
			if (service == "") == (endpoint == "") || StringValue(n.ConnectionNotificationArn) == "" || len(n.ConnectionEvents) == 0 {
				if err := g.skipResource(importreport.ReasonIncompleteDiscovery, endpointNotificationKind, id, "AWS did not report one service or endpoint, a topic and events"); err != nil {
					return err
				}
				continue
			}
			if service != "" {
				services[service] = true
			} else {
				endpoints[endpoint] = true
			}
			found = append(found, n)
		}
	}
	owned := map[string]bool{}
	if len(services) != 0 {
		err := ownEndpointServices(svc, services, func(service *types.ServiceConfiguration) {
			if !aws.ToBool(service.ManagesVpcEndpoints) && service.ServiceState != types.ServiceStateDeleting && service.ServiceState != types.ServiceStateDeleted {
				owned[StringValue(service.ServiceId)] = true
			}
		})
		if err != nil {
			return awsDiscoveryError("the services of VPC endpoint connection notifications (ec2:DescribeVpcEndpointServiceConfigurations)", err)
		}
	}
	if len(endpoints) != 0 {
		caller, err := account()
		if err != nil {
			return err
		}
		if err := ownEndpoints(svc, endpoints, caller, owned); err != nil {
			return awsDiscoveryError("the endpoints of VPC endpoint connection notifications (ec2:DescribeVpcEndpoints)", err)
		}
	}
	for _, n := range found {
		id := StringValue(n.ConnectionNotificationId)
		if !owned[cmp.Or(StringValue(n.ServiceId), StringValue(n.VpcEndpointId))] {
			if err := g.skipResource(importreport.ReasonOwnership, endpointNotificationKind, id, "its endpoint service or endpoint is not managed by this account"); err != nil {
				return err
			}
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, id, "aws_vpc_endpoint_connection_notification", "aws", nil))
	}
	return nil
}

// Unlike DescribeVpcEndpointServices, this only lists services we provide.
func ownEndpointServices(svc ec2.DescribeVpcEndpointServiceConfigurationsAPIClient, ids map[string]bool, visit func(*types.ServiceConfiguration)) error {
	seen := awsPageTokens{}
	pages := ec2.NewDescribeVpcEndpointServiceConfigurationsPaginator(svc, &ec2.DescribeVpcEndpointServiceConfigurationsInput{Filters: endpointIDFilter("service-id", ids)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeVpcEndpointServiceConfigurations", page.NextToken, false); err != nil {
			return err
		}
		for i := range page.ServiceConfigurations {
			visit(&page.ServiceConfigurations[i])
		}
	}
	return nil
}

// ownEndpoints adds the caller's endpoints. One that awaits acceptance or was
// rejected is still ours, unlike one that another AWS service manages.
func ownEndpoints(svc *ec2SDKReader, ids map[string]bool, caller string, owned map[string]bool) error {
	seen := awsPageTokens{}
	pages := ec2.NewDescribeVpcEndpointsPaginator(svc, &ec2.DescribeVpcEndpointsInput{Filters: endpointIDFilter("vpc-endpoint-id", ids)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeVpcEndpoints", page.NextToken, false); err != nil {
			return err
		}
		for _, endpoint := range page.VpcEndpoints {
			// EC2 also returns lower-case states.
			state := string(endpoint.State)
			if StringValue(endpoint.OwnerId) == caller && !aws.ToBool(endpoint.RequesterManaged) &&
				!strings.EqualFold(state, string(types.StateDeleting)) && !strings.EqualFold(state, string(types.StateDeleted)) {
				owned[StringValue(endpoint.VpcEndpointId)] = true
			}
		}
	}
	return nil
}

// EC2 accepts up to 200 values in a filter. A longer list reads everything.
func endpointIDFilter(name string, ids map[string]bool) []types.Filter {
	if len(ids) == 0 || len(ids) > 200 {
		return nil
	}
	return []types.Filter{{Name: aws.String(name), Values: slices.Sorted(maps.Keys(ids))}}
}

func vpcEndpointServiceImportable(service types.ServiceConfiguration) bool {
	if service.ServiceState != types.ServiceStateAvailable || service.AcceptanceRequired == nil || aws.ToBool(service.ManagesVpcEndpoints) {
		return false
	}
	// The provider requires one load balancer family and reads the permission
	// list into allowed_principals. Do not also emit separate principal grants.
	return (len(service.NetworkLoadBalancerArns) > 0) != (len(service.GatewayLoadBalancerArns) > 0)
}
