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
