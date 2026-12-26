// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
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

func endpointNotification(id, parent string) string {
	return `<item><connectionNotificationId>` + id + `</connectionNotificationId>` + parent + `<connectionNotificationType>Topic</connectionNotificationType>
		<connectionNotificationArn>arn:aws:sns:us-east-1:210987654321:alerts</connectionNotificationArn><connectionEvents><item>Accept</item></connectionEvents></item>`
}

// Notifications carry no owner, so the parents decide which ones are ours.
func endpointNotifications(t *testing.T, filter string, deny string) (*VpcEndpointServiceGenerator, []string, error) {
	t.Helper()
	var actions []string
	service := func(id, extra string) string {
		return `<item><serviceId>` + id + `</serviceId><serviceState>Available</serviceState>` + extra + `</item>`
	}
	endpoint := func(id, owner, extra string) string {
		return `<item><vpcEndpointId>` + id + `</vpcEndpointId><ownerId>` + owner + `</ownerId>` + extra + `</item>`
	}
	g := &VpcEndpointServiceGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
		action := r.FormValue("Action")
		actions = append(actions, action)
		if action == deny {
			return discoveryXML(403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code></Error></Errors></Response>`)
		}
		body := ""
		switch action {
		case "GetCallerIdentity":
			return discoveryXML(200, discoveryIdentity)
		case "DescribeVpcEndpointConnectionNotifications":
			if r.FormValue("NextToken") == "" {
				body = `<connectionNotificationSet>` + endpointNotification("nfn-foreign-service", `<serviceId>vpce-svc-foreign</serviceId>`) +
					endpointNotification("nfn-foreign", `<vpcEndpointId>vpce-foreign</vpcEndpointId>`) +
					endpointNotification("nfn-requester", `<vpcEndpointId>vpce-requester</vpcEndpointId>`) +
					endpointNotification("nfn-managed", `<serviceId>vpce-svc-managed</serviceId>`) +
					endpointNotification("nfn-ambiguous", `<serviceId>vpce-svc-own</serviceId><vpcEndpointId>vpce-own</vpcEndpointId>`) +
					`</connectionNotificationSet><nextToken>two</nextToken>`
			} else {
				body = `<connectionNotificationSet>` + endpointNotification("nfn-service", `<serviceId>vpce-svc-own</serviceId>`) +
					endpointNotification("nfn-endpoint", `<vpcEndpointId>vpce-own</vpcEndpointId>`) + `</connectionNotificationSet>`
			}
		case "DescribeVpcEndpointServiceConfigurations":
			// No load balancer or acceptance flag: ours, but not importable itself.
			body = `<serviceConfigurationSet>` + service("vpce-svc-own", "") + service("vpce-svc-managed", `<managesVpcEndpoints>true</managesVpcEndpoints>`) + `</serviceConfigurationSet>`
		case "DescribeVpcEndpoints":
			body = `<vpcEndpointSet>` + endpoint("vpce-own", networkTestAccount, `<state>pendingAcceptance</state>`) + endpoint("vpce-foreign", "210987654321", `<state>available</state>`) +
				endpoint("vpce-requester", networkTestAccount, `<state>available</state><requesterManaged>true</requesterManaged>`) + `</vpcEndpointSet>`
		default:
			t.Errorf("unexpected request %v", r.Form)
		}
		return discoveryXML(200, "<"+action+"Response>"+body+"</"+action+"Response>")
	})}
	if filter != "" {
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
	}
	err := g.InitResources()
	return g, actions, err
}

func TestVPCEndpointNotificationOwnership(t *testing.T) {
	g, _, err := endpointNotifications(t, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := awsResourceIDs(g.Resources, "aws_vpc_endpoint_connection_notification"); len(g.Resources) != 2 || !slices.Equal(got, []string{"nfn-endpoint", "nfn-service"}) {
		t.Fatalf("notifications: %v, resources: %v", got, g.Resources)
	}
}

func TestVPCEndpointNotificationScope(t *testing.T) {
	// Selecting a service must not require permission to list notifications.
	_, actions, err := endpointNotifications(t, "vpc_endpoint_service=vpce-svc-own", "")
	if err != nil || !slices.Equal(actions, []string{"DescribeVpcEndpointServiceConfigurations"}) {
		t.Fatalf("service filter: %v, %v", actions, err)
	}
	g, actions, err := endpointNotifications(t, "vpc_endpoint_connection_notification=nfn-service", "")
	if err != nil || len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "nfn-service" || slices.Contains(actions, "DescribeVpcEndpoints") {
		t.Fatalf("notification filter: %v, %v, %v", g.Resources, actions, err)
	}
	for _, id := range []string{"nfn-foreign", "nfn-foreign-service", "nfn-requester", "nfn-managed", "nfn-ambiguous"} {
		if _, _, err := endpointNotifications(t, "vpc_endpoint_connection_notification="+id, ""); err == nil || !strings.Contains(err.Error(), id) {
			t.Errorf("exact request for %s: %v", id, err)
		}
	}
}

func TestVPCEndpointNotificationDenied(t *testing.T) {
	for _, action := range []string{"DescribeVpcEndpointConnectionNotifications", "DescribeVpcEndpointServiceConfigurations", "DescribeVpcEndpoints", "GetCallerIdentity"} {
		_, _, err := endpointNotifications(t, "vpc_endpoint_connection_notification=nfn-service:nfn-endpoint", action)
		if !awsDenied(err) {
			t.Errorf("%s: %v", action, err)
		}
		// Notification imports newly need these reads. Say what to grant.
		guidance, ok := errors.AsType[importreport.Guidance](err)
		if action != "GetCallerIdentity" && (!ok || !strings.Contains(string(guidance), "ec2:"+action)) {
			t.Errorf("%s: missing permission in %q", action, guidance)
		}
	}
}
