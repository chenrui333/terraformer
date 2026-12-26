// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestAutoScalingTrafficSourceOwnership(t *testing.T) {
	classic := map[string]any{"type": "elb", "identifier": "web"}
	target := map[string]any{"type": "elbv2", "identifier": "arn:target"}
	lattice := map[string]any{"type": "vpc-lattice", "identifier": "arn:lattice"}
	for _, tc := range []struct {
		name string
		in   map[string]any
		want map[string]any
	}{
		{"classic", map[string]any{"traffic_source": []any{classic}, "load_balancers": []any{"web"}}, map[string]any{"load_balancers": []any{"web"}}},
		{"target", map[string]any{"traffic_source": []any{target}, "target_group_arns": []any{"arn:target"}}, map[string]any{"target_group_arns": []any{"arn:target"}}},
		{"lattice", map[string]any{"traffic_source": []any{lattice}}, map[string]any{"traffic_source": []any{lattice}}},
		{"mixed", map[string]any{"traffic_source": []any{target, lattice, classic}, "target_group_arns": []any{"arn:target"}, "load_balancers": []any{"web"}},
			map[string]any{"traffic_source": []any{target, lattice, classic}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var g AutoScalingGenerator
			r := terraformutils.NewSimpleResource("blue", "blue", "aws_autoscaling_group", "aws", nil)
			r.Item = tc.in
			g.Resources = []terraformutils.Resource{r}
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			if got := g.Resources[0].Item; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("attachments = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAutoScalingPostConvertHookLinksLaunchConfiguration(t *testing.T) {
	autoscalingGroup := terraformutils.NewResource(
		"app-asg",
		"app-asg",
		"aws_autoscaling_group",
		"aws",
		map[string]string{"launch_configuration": "app-lc"},
		AsgAllowEmptyValues,
		map[string]interface{}{},
	)
	launchConfiguration := terraformutils.NewResource(
		"app-lc",
		"app-lc",
		"aws_launch_configuration",
		"aws",
		map[string]string{"name": "app-lc"},
		AsgAllowEmptyValues,
		map[string]interface{}{},
	)
	generator := AutoScalingGenerator{
		AWSService: AWSService{
			Service: terraformutils.Service{
				Resources: []terraformutils.Resource{autoscalingGroup, launchConfiguration},
			},
		},
	}

	if err := generator.PostConvertHook(); err != nil {
		t.Fatalf("PostConvertHook() error = %v", err)
	}

	want := "${aws_launch_configuration." + launchConfiguration.ResourceName + ".name}"
	if got := generator.Resources[0].Item["launch_configuration"]; got != want {
		t.Fatalf("launch_configuration = %q, want %q", got, want)
	}
}

func TestAutoScalingPostConvertHookSkipsMalformedResources(t *testing.T) {
	autoscalingGroup := terraformutils.NewResource(
		"app-asg",
		"app-asg",
		"aws_autoscaling_group",
		"aws",
		map[string]string{"launch_configuration": "missing-lc"},
		AsgAllowEmptyValues,
		map[string]interface{}{},
	)
	launchConfiguration := terraformutils.NewResource(
		"app-lc",
		"app-lc",
		"aws_launch_configuration",
		"aws",
		map[string]string{},
		AsgAllowEmptyValues,
		map[string]interface{}{},
	)
	generator := AutoScalingGenerator{
		AWSService: AWSService{
			Service: terraformutils.Service{
				Resources: []terraformutils.Resource{
					{},
					autoscalingGroup,
					launchConfiguration,
				},
			},
		},
	}

	if err := generator.PostConvertHook(); err != nil {
		t.Fatalf("PostConvertHook() error = %v", err)
	}
	if generator.Resources[1].Item != nil {
		t.Fatalf("unmatched autoscaling group item = %#v, want nil", generator.Resources[1].Item)
	}
}

func TestLaunchTemplateConfigKeepsOnlyAcceptedArguments(t *testing.T) {
	var g AutoScalingGenerator
	r := terraformutils.NewSimpleResource("lt-1", "workers", "aws_launch_template", "aws", nil)
	r.Item = map[string]any{
		"name": "workers-20240102030405060700000001", "name_prefix": "workers-",
		"block_device_mappings": []any{
			map[string]any{"ebs": []any{map[string]any{"volume_size": "40", "throughput": "0", "volume_initialization_rate": "0"}}},
			map[string]any{"ebs": []any{map[string]any{"volume_size": "80", "throughput": "250", "volume_initialization_rate": "0"}}},
		},
		"metadata_options": []any{map[string]any{"http_tokens": "required", "http_put_response_hop_limit": "0"}},
		"network_interfaces": []any{map[string]any{"device_index": "0", "connection_tracking_specification": []any{
			map[string]any{"tcp_established_timeout": "600", "udp_stream_timeout": "0", "udp_timeout": "0"},
		}}},
		"instance_requirements": []any{map[string]any{
			"spot_max_price_percentage_over_lowest_price":             "50",
			"max_spot_price_as_percentage_of_optimal_on_demand_price": "0",
			"on_demand_max_price_percentage_over_lowest_price":        "0",
			"excluded_instance_types":                                 []any{"m5.*"},
			"accelerator_count":                                       []any{map[string]any{"min": "1", "max": "4"}},
			"memory_mib":                                              []any{map[string]any{"min": "4096", "max": "0"}},
		}},
	}
	want := map[string]any{
		"name": "workers-20240102030405060700000001",
		"block_device_mappings": []any{
			map[string]any{"ebs": []any{map[string]any{"volume_size": "40"}}},
			map[string]any{"ebs": []any{map[string]any{"volume_size": "80", "throughput": "250"}}},
		},
		"metadata_options": []any{map[string]any{"http_tokens": "required"}},
		"network_interfaces": []any{map[string]any{"device_index": "0", "connection_tracking_specification": []any{
			map[string]any{"tcp_established_timeout": "600"},
		}}},
		"instance_requirements": []any{map[string]any{
			"spot_max_price_percentage_over_lowest_price": "50",
			"excluded_instance_types":                     []any{"m5.*"},
			"accelerator_count":                           []any{map[string]any{"min": "1", "max": "4"}},
			"memory_mib":                                  []any{map[string]any{"min": "4096"}},
		}},
	}
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if got := g.Resources[0].Item; !reflect.DeepEqual(got, want) {
		t.Fatalf("launch template = %v, want %v", got, want)
	}
}

func TestLaunchTemplateZeroRequirementBounds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want map[string]any
	}{
		{"accelerator_count", map[string]any{"min": "0", "max": "4"}, map[string]any{"max": "4"}},
		{"accelerator_count", map[string]any{"min": "1", "max": "0"}, map[string]any{"min": "1"}},
		{"network_interface_count", map[string]any{"min": "0", "max": "4"}, map[string]any{"max": "4"}},
		{"baseline_ebs_bandwidth_mbps", map[string]any{"min": "0", "max": "0"}, map[string]any{}},
		{"memory_mib", map[string]any{"min": "1024", "max": "0"}, map[string]any{"min": "1024"}},
		{"vcpu_count", map[string]any{"min": "1", "max": "4"}, map[string]any{"min": "1", "max": "4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := map[string]any{"instance_requirements": []any{map[string]any{tc.name: []any{tc.in}}}}
			launchTemplateConfig(item)
			got := nestedBlocks(nestedBlocks(item, "instance_requirements")[0], tc.name)
			if want := []map[string]any{tc.want}; !reflect.DeepEqual(got, want) {
				t.Fatalf("limits = %v, want %v", got, want)
			}
		})
	}
}

func launchTemplateWithZeroBounds(field, version string) terraformutils.Resource {
	r := terraformutils.NewSimpleResource("lt-1", "example", "aws_launch_template", "aws", nil)
	r.InstanceState.Attributes["latest_version"] = version
	r.Item = map[string]any{"instance_requirements": []any{map[string]any{
		field: []any{map[string]any{"min": "0", "max": "0"}},
	}}}
	return r
}

func TestLaunchTemplateUnrepresentableBounds(t *testing.T) {
	for _, field := range []string{"memory_mib", "vcpu_count", "accelerator_count"} {
		t.Run(field, func(t *testing.T) {
			checkDiscoverySkip(t, "launch_template", "lt-1", func(t *testing.T, filter string) error {
				g := AutoScalingGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
					if field != "accelerator_count" || r.FormValue("Action") != "DescribeLaunchTemplateVersions" ||
						r.FormValue("LaunchTemplateId") != "lt-1" || r.FormValue("LaunchTemplateVersion.1") != "7" {
						t.Fatalf("unexpected request for %s: %v", field, r.Form)
					}
					return discoveryXML(200, `<DescribeLaunchTemplateVersionsResponse><launchTemplateVersionSet><item>
						<launchTemplateId>lt-1</launchTemplateId><versionNumber>7</versionNumber>
						<launchTemplateData><instanceRequirements><acceleratorCount><min>0</min></acceleratorCount></instanceRequirements></launchTemplateData>
						</item></launchTemplateVersionSet></DescribeLaunchTemplateVersionsResponse>`)
				})}
				if err := g.ParseFilters([]string{filter}); err != nil {
					t.Fatal(err)
				}
				g.Resources = []terraformutils.Resource{launchTemplateWithZeroBounds(field, "7")}
				err := g.PostConvertHook()
				if err == nil && len(g.Resources) != 0 {
					t.Fatalf("imported unrepresentable %s", field)
				}
				return err
			})
		})
	}
}

func TestLaunchTemplateVerificationStopsWithImport(t *testing.T) {
	for _, mode := range []string{"cancelled", "failed refresh", "auth skipped", "cancel during read"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			report := importreport.New()
			// A failed prior region must not prevent verification in this one.
			report.Add(importreport.ResourceEvent{Status: importreport.StatusFailed})
			start := report.EventCount()
			switch mode {
			case "cancelled":
				cancel()
			case "failed refresh":
				report.Add(importreport.ResourceEvent{Status: importreport.StatusFailed})
			case "auth skipped":
				report.Add(importreport.ResourceEvent{Status: importreport.StatusSkipped, Category: importreport.CategoryAuth})
			}
			calls := 0
			g := AutoScalingGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
				calls++
				if mode != "cancel during read" || calls != 1 {
					t.Fatalf("unexpected EC2 request %d", calls)
				}
				cancel()
				if r.Context().Err() != context.Canceled {
					t.Fatal("EC2 request did not receive import cancellation")
				}
				return discoveryXML(200, `<DescribeLaunchTemplateVersionsResponse><launchTemplateVersionSet><item>
					<launchTemplateId>lt-1</launchTemplateId><versionNumber>7</versionNumber>
					<launchTemplateData><instanceRequirements><acceleratorCount><max>0</max></acceleratorCount></instanceRequirements></launchTemplateData>
					</item></launchTemplateVersionSet></DescribeLaunchTemplateVersionsResponse>`)
			})}
			first := launchTemplateWithZeroBounds("accelerator_count", "7")
			second := launchTemplateWithZeroBounds("accelerator_count", "8")
			second.InstanceState.ID = "lt-2"
			g.Resources = []terraformutils.Resource{first, second}
			mapping := terraformutils.NewProvidersMapping(nil)
			mapping.AddService("auto_scaling", &AwsFacade{service: &g})
			mapping.CleanupProviders(ctx, report, start)
			if mode == "cancel during read" && calls != 1 {
				t.Fatalf("wanted one in-flight read, got %d", calls)
			}
		})
	}
}

func TestLaunchTemplateAmbiguousCountFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		status        int
		body          string
	}{
		{"missing version", "", 0, ""},
		{"moving version", "$Latest", 0, ""},
		{"denied", "7", 403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>private</Message></Error></Errors></Response>`},
		{"missing result", "7", 200, `<DescribeLaunchTemplateVersionsResponse/>`},
		{"missing requirements", "7", 200, `<DescribeLaunchTemplateVersionsResponse><launchTemplateVersionSet><item>
			<launchTemplateId>lt-1</launchTemplateId><versionNumber>7</versionNumber><launchTemplateData><userData>private</userData></launchTemplateData>
			</item></launchTemplateVersionSet></DescribeLaunchTemplateVersionsResponse>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := AutoScalingGenerator{AWSService: discoveryService(func(*http.Request) (*http.Response, error) {
				if tc.status == 0 {
					t.Fatal("queried EC2 without an immutable version")
				}
				return discoveryXML(tc.status, tc.body)
			})}
			g.Resources = []terraformutils.Resource{launchTemplateWithZeroBounds("accelerator_count", tc.version)}
			if err := g.PostConvertHook(); err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("expected a safe version read error, got %v", err)
			}
		})
	}
}
