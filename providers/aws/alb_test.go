// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func captureDiscoveryLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &output
}

func queryAction(t *testing.T, r *http.Request) (string, url.Values) {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := url.ParseQuery(string(body))
	if err != nil {
		t.Fatal(err)
	}
	return fields.Get("Action"), fields
}

func albTestTags(fields url.Values) string {
	var tags strings.Builder
	tags.WriteString("<TagDescriptions>")
	for key, values := range fields {
		if !strings.HasPrefix(key, "ResourceArns.member.") {
			continue
		}
		fmt.Fprintf(&tags, "<member><ResourceArn>%s</ResourceArn>", values[0])
		if values[0] == "tg/controller" {
			tags.WriteString("<Tags><member><Key>service.k8s.aws/stack</Key><Value>web/api</Value></member></Tags>")
		}
		tags.WriteString("</member>")
	}
	return tags.String() + "</TagDescriptions>"
}

func TestALBImportsImpairedLoadBalancers(t *testing.T) {
	output := captureDiscoveryLog(t)
	var listened []string
	g := AlbGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
		action, fields := queryAction(t, r)
		body := ""
		switch action {
		case "DescribeLoadBalancers":
			for _, state := range []string{"active", "active_impaired", "provisioning", "failed"} {
				body += fmt.Sprintf("<member><LoadBalancerArn>lb/%s</LoadBalancerArn><LoadBalancerName>%s</LoadBalancerName><State><Code>%s</Code></State></member>", state, state, state)
			}
			body = "<LoadBalancers>" + body + "</LoadBalancers>"
		case "DescribeListeners":
			listened = append(listened, fields.Get("LoadBalancerArn"))
		case "DescribeTags":
			body = albTestTags(fields)
		}
		return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", action, body))
	})}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	want := []string{"lb/active", "lb/active_impaired"}
	var got []string
	for _, resource := range g.Resources {
		got = append(got, resource.InstanceState.ID)
	}
	if !slices.Equal(got, want) || !slices.Equal(listened, want) {
		t.Fatalf("load balancers = %v, listener parents = %v, want %v", got, listened, want)
	}
	for _, id := range []string{"lb/provisioning", "lb/failed"} {
		if !strings.Contains(output.String(), id) {
			t.Errorf("no diagnostic for %s: %s", id, output)
		}
	}
}

func TestALBSkipsServiceManagedTargets(t *testing.T) {
	for _, denied := range []string{"", "ecs", "autoscaling"} {
		t.Run("denied="+denied, func(t *testing.T) {
			output := captureDiscoveryLog(t)
			g := AlbGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
				service, _, _ := strings.Cut(r.URL.Host, ".")
				if service == denied {
					if service == "ecs" {
						return discoveryXML(403, `{"__type":"AccessDeniedException","message":"denied"}`)
					}
					return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>denied</Message></Error></ErrorResponse>`)
				}
				if service == "ecs" {
					_, operation, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
					body, ok := map[string]string{
						"ListClusters": `{"clusterArns":["arn:aws:ecs:us-east-1:123456789012:cluster/web"]}`,
						"ListServices": `{"serviceArns":["arn:aws:ecs:us-east-1:123456789012:service/web/api"]}`,
						"DescribeServices": `{"services":[{"loadBalancers":[{"targetGroupArn":"tg/blue","advancedConfiguration":{"alternateTargetGroupArn":"tg/green"}}],
							"taskSets":[{"loadBalancers":[{"targetGroupArn":"tg/task-set"}]}]}]}`,
					}[operation]
					if !ok {
						t.Errorf("unexpected ECS request %s", operation)
					}
					return discoveryXML(200, body)
				}
				action, fields := queryAction(t, r)
				body := ""
				switch action {
				case "DescribeTargetGroups":
					for _, group := range [][2]string{{"blue", "ip"}, {"green", "ip"}, {"task-set", "instance"}, {"scaled", "instance"}, {"source", "instance"}, {"static", "ip"}, {"function", "lambda"}, {"controller", "ip"}} {
						body += fmt.Sprintf("<member><TargetGroupArn>tg/%s</TargetGroupArn><TargetGroupName>%s</TargetGroupName><TargetType>%s</TargetType></member>", group[0], group[0], group[1])
					}
					body = "<TargetGroups>" + body + "</TargetGroups>"
				case "DescribeTags":
					body = albTestTags(fields)
				case "DescribeTargetHealth":
					if fields.Get("TargetGroupArn") == "tg/controller" {
						t.Fatal("queried Kubernetes-managed targets")
					}
					// i-static was added to the scaled groups by hand.
					targets := map[string]string{"tg/scaled": "i-scaled i-static", "tg/source": "i-scaled i-static", "tg/static": "10.0.0.9 10.0.0.10"}[fields.Get("TargetGroupArn")]
					if targets == "" {
						targets = "member"
					}
					for _, id := range strings.Fields(targets) {
						reason := ""
						if id == "10.0.0.10" {
							reason = "Target.DeregistrationInProgress"
						}
						body += fmt.Sprintf("<member><Target><Id>%s</Id></Target><TargetHealth><Reason>%s</Reason></TargetHealth></member>", id, reason)
					}
					body = "<TargetHealthDescriptions>" + body + "</TargetHealthDescriptions>"
				case "DescribeAutoScalingGroups":
					instances := "<Instances><member><InstanceId>i-scaled</InstanceId></member></Instances>"
					body = "<AutoScalingGroups><member>" + instances + "<TargetGroupARNs><member>tg/scaled</member></TargetGroupARNs></member><member>" +
						instances + "<TrafficSources><member><Identifier>tg/source</Identifier><Type>elbv2</Type></member></TrafficSources></member></AutoScalingGroups>"
				}
				return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", action, body))
			})}
			err := g.InitResources()
			if denied != "" {
				if err == nil || !strings.Contains(err.Error(), "AccessDenied") {
					t.Fatalf("unproven target ownership was accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, resource := range resourcesOfType(g.Resources, "aws_lb_target_group_attachment") {
				got = append(got, resource.InstanceState.ID)
			}
			if want := []string{"tg/scaled,i-static", "tg/source,i-static", "tg/static,10.0.0.9", "tg/function,member"}; !slices.Equal(got, want) {
				t.Fatalf("attachments = %v, want %v", got, want)
			}
			if !strings.Contains(output.String(), "tg/blue") || strings.Contains(output.String(), "tg/static") {
				t.Errorf("wrong managed target diagnostic: %s", output)
			}
		})
	}
}

func TestALBTypedFiltersLimitTargetReads(t *testing.T) {
	for _, tc := range []struct {
		filter string
		reads  bool
	}{
		{"aws_lb=lb/web", false},
		{"aws_lb_target_group_attachment='tg/web,i-web'", true},
		{"aws_instance=i-web", true},
		{"Name=tags.Environment;Value=prod", true},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			g := AlbGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
				switch service, _, _ := strings.Cut(r.URL.Host, "."); service {
				case "ecs":
					return discoveryXML(403, `{"__type":"AccessDeniedException","message":"denied"}`)
				case "autoscaling":
					return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>denied</Message></Error></ErrorResponse>`)
				}
				action, fields := queryAction(t, r)
				body := ""
				switch action {
				case "DescribeTags":
					body = albTestTags(fields)
				case "DescribeLoadBalancers":
					body = "<LoadBalancers><member><LoadBalancerArn>lb/web</LoadBalancerArn><LoadBalancerName>web</LoadBalancerName><State><Code>active</Code></State></member></LoadBalancers>"
				case "DescribeTargetGroups":
					body = "<TargetGroups><member><TargetGroupArn>tg/web</TargetGroupArn><TargetGroupName>web</TargetGroupName><TargetType>instance</TargetType></member></TargetGroups>"
				case "DescribeTargetHealth":
					body = "<TargetHealthDescriptions><member><Target><Id>i-web</Id></Target></member></TargetHealthDescriptions>"
				}
				return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", action, body))
			})}
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
			err := g.InitResources()
			if tc.reads {
				if err == nil || !strings.Contains(err.Error(), "AccessDenied") {
					t.Fatalf("selected attachments skipped the ownership read: %v", err)
				}
				return
			}
			if err != nil || len(resourcesOfType(g.Resources, "aws_lb")) != 1 {
				t.Fatalf("a load balancer selection needed target ownership: %v, %v", g.Resources, err)
			}
		})
	}
}

func TestALBRejectsRepeatedMarkers(t *testing.T) {
	calls := 0
	g := AlbGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
		if calls++; calls > 2 {
			t.Fatal("repeated a marker")
		}
		action, _ := queryAction(t, r)
		return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult><NextMarker>cycle</NextMarker></%[1]sResult></%[1]sResponse>", action))
	})}
	if err := g.InitResources(); err == nil || !strings.Contains(err.Error(), "repeated continuation token") {
		t.Fatalf("accepted a repeated marker: %v", err)
	}
}

func TestALBPostConvertPreservesSubnetAddressesAndLogBuckets(t *testing.T) {
	for _, tt := range []struct{ kind, keep, drop string }{
		{"application", "subnets", "subnet_mapping"},
		{"network", "subnet_mapping", "subnets"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			lb := terraformutils.NewResource("arn", "web", "aws_lb", "aws", map[string]string{
				"load_balancer_type":          tt.kind,
				"connection_logs.0.enabled":   "false",
				"health_check_logs.0.enabled": "false",
				"access_logs.0.enabled":       "false",
				"access_logs.0.bucket":        "audit",
			}, nil, nil)
			lb.Item = map[string]interface{}{
				"subnets":           []interface{}{"subnet-a"},
				"subnet_mapping":    []interface{}{map[string]interface{}{"subnet_id": "subnet-a", "allocation_id": "eipalloc-1"}},
				"connection_logs":   []interface{}{map[string]interface{}{"enabled": false}},
				"health_check_logs": []interface{}{map[string]interface{}{"enabled": false}},
				"access_logs":       []interface{}{map[string]interface{}{"enabled": false, "bucket": "audit"}},
			}
			var g AlbGenerator
			g.Resources = []terraformutils.Resource{lb}
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			if lb.Item[tt.keep] == nil || lb.Item[tt.drop] != nil || lb.Item["access_logs"] == nil ||
				lb.Item["connection_logs"] != nil || lb.Item["health_check_logs"] != nil {
				t.Fatalf("unexpected load balancer configuration: %v", lb.Item)
			}
		})
	}
}

func TestALBTargetControlPort(t *testing.T) {
	for _, port := range []string{"0", "8123"} {
		group := terraformutils.NewResource("arn", "api", "aws_lb_target_group", "aws", map[string]string{"target_control_port": port}, nil, nil)
		group.Item = map[string]interface{}{"target_control_port": port}
		var g AlbGenerator
		g.Resources = []terraformutils.Resource{group}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if got, ok := group.Item["target_control_port"]; ok != (port != "0") || ok && got != port {
			t.Errorf("control port %s: got %v", port, group.Item)
		}
	}
}

func TestListenerSupportsCertificates(t *testing.T) {
	tests := []struct {
		name     string
		protocol types.ProtocolEnum
		want     bool
	}{
		{name: "https", protocol: types.ProtocolEnumHttps, want: true},
		{name: "tls", protocol: types.ProtocolEnumTls, want: true},
		{name: "http", protocol: types.ProtocolEnumHttp, want: false},
		{name: "tcp", protocol: types.ProtocolEnumTcp, want: false},
		{name: "udp", protocol: types.ProtocolEnumUdp, want: false},
		{name: "tcp udp", protocol: types.ProtocolEnumTcpUdp, want: false},
		{name: "geneve", protocol: types.ProtocolEnumGeneve, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := listenerSupportsCertificates(tt.protocol); got != tt.want {
				t.Fatalf("listenerSupportsCertificates(%q) = %t, want %t", tt.protocol, got, tt.want)
			}
		})
	}
}

func TestNewALBTargetGroupAttachmentResource(t *testing.T) {
	targetGroupARN := "arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/app/abc"
	resource, ok := newALBTargetGroupAttachmentResource(targetGroupARN, &types.TargetDescription{
		Id:               aws.String("10.0.0.12"),
		Port:             aws.Int32(8080),
		AvailabilityZone: aws.String("us-east-1a"),
	})
	if !ok {
		t.Fatal("newALBTargetGroupAttachmentResource() ok = false, want true")
	}
	if got := resource.InstanceInfo.Type; got != "aws_lb_target_group_attachment" {
		t.Fatalf("resource type = %q, want aws_lb_target_group_attachment", got)
	}
	wantID := targetGroupARN + ",10.0.0.12,8080,us-east-1a"
	if got := resource.InstanceState.ID; got != wantID {
		t.Fatalf("state ID = %q, want %q", got, wantID)
	}
	attrs := resource.InstanceState.Attributes
	if attrs["target_group_arn"] != targetGroupARN {
		t.Fatalf("target_group_arn = %q, want %q", attrs["target_group_arn"], targetGroupARN)
	}
	if attrs["target_id"] != "10.0.0.12" {
		t.Fatalf("target_id = %q, want 10.0.0.12", attrs["target_id"])
	}
	if attrs["port"] != "8080" {
		t.Fatalf("port = %q, want 8080", attrs["port"])
	}
	if attrs["availability_zone"] != "us-east-1a" {
		t.Fatalf("availability_zone = %q, want us-east-1a", attrs["availability_zone"])
	}
}

func TestNewALBTargetGroupAttachmentResourceWithAvailabilityZoneOnly(t *testing.T) {
	targetGroupARN := "arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/app/abc"
	resource, ok := newALBTargetGroupAttachmentResource(targetGroupARN, &types.TargetDescription{
		Id:               aws.String("i-123"),
		AvailabilityZone: aws.String("all"),
	})
	if !ok {
		t.Fatal("newALBTargetGroupAttachmentResource() ok = false, want true")
	}
	wantID := targetGroupARN + ",i-123,,all"
	if got := resource.InstanceState.ID; got != wantID {
		t.Fatalf("state ID = %q, want %q", got, wantID)
	}
}

func TestNewALBTargetGroupAttachmentResourcePortOnly(t *testing.T) {
	targetGroupARN := "arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/app/abc"
	resource, ok := newALBTargetGroupAttachmentResource(targetGroupARN, &types.TargetDescription{
		Id:   aws.String("10.0.0.12"),
		Port: aws.Int32(8080),
	})
	if !ok {
		t.Fatal("newALBTargetGroupAttachmentResource() ok = false, want true")
	}
	wantID := targetGroupARN + ",10.0.0.12,8080"
	if got := resource.InstanceState.ID; got != wantID {
		t.Fatalf("state ID = %q, want %q", got, wantID)
	}
}

func TestNewALBTargetGroupAttachmentResourceMinimal(t *testing.T) {
	targetGroupARN := "arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/app/abc"
	resource, ok := newALBTargetGroupAttachmentResource(targetGroupARN, &types.TargetDescription{
		Id: aws.String("i-123"),
	})
	if !ok {
		t.Fatal("newALBTargetGroupAttachmentResource() ok = false, want true")
	}
	wantID := targetGroupARN + ",i-123"
	if got := resource.InstanceState.ID; got != wantID {
		t.Fatalf("state ID = %q, want %q", got, wantID)
	}
}

func TestNewALBTargetGroupAttachmentResourceSkipsIncompleteTargets(t *testing.T) {
	if _, ok := newALBTargetGroupAttachmentResource("", &types.TargetDescription{Id: aws.String("i-123")}); ok {
		t.Fatal("target without target group ARN should be skipped")
	}
	if _, ok := newALBTargetGroupAttachmentResource("target-group", &types.TargetDescription{}); ok {
		t.Fatal("target without ID should be skipped")
	}
	if _, ok := newALBTargetGroupAttachmentResource("target-group", nil); ok {
		t.Fatal("nil target should be skipped")
	}
}

// AWS returns the mode "off" for each HTTPS listener. The state has false for the
// unset argument next to it, but the provider refuses to plan both.
func TestListenerWithoutMutualTLS(t *testing.T) {
	for mode, want := range map[string]map[string]any{
		"off":         {"mode": "off"},
		"passthrough": {"mode": "passthrough"},
		"verify":      {"mode": "verify", "ignore_client_certificate_expiry": "false"},
	} {
		g := &AlbGenerator{}
		r := terraformutils.NewSimpleResource("listener", "listener", "aws_lb_listener", "aws", nil)
		r.InstanceState.Attributes["mutual_authentication.0.mode"] = mode
		block := map[string]any{"mode": mode, "ignore_client_certificate_expiry": "false"}
		r.Item = map[string]any{"mutual_authentication": []any{block}}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(block, want) {
			t.Errorf("got %v, want %v", block, want)
		}
	}
}
