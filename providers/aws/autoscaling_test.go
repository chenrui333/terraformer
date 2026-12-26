// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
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
			"accelerator_count":                                       []any{map[string]any{"min": "0", "max": "0"}},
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
			"accelerator_count":                           []any{map[string]any{"max": "0"}},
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
		{"accelerator_count", map[string]any{"min": "0", "max": "0"}, map[string]any{"max": "0"}},
		{"accelerator_count", map[string]any{"min": "1", "max": "0"}, map[string]any{"min": "1"}},
		{"network_interface_count", map[string]any{"min": "0", "max": "4"}, map[string]any{"max": "4"}},
		{"baseline_ebs_bandwidth_mbps", map[string]any{"min": "0", "max": "0"}, map[string]any{}},
		{"memory_mib", map[string]any{"min": "0", "max": "0"}, map[string]any{"min": "0"}},
		{"vcpu_count", map[string]any{"min": "0", "max": "4"}, map[string]any{"min": "0", "max": "4"}},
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
