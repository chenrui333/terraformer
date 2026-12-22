// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/applicationautoscaling"
	"github.com/aws/aws-sdk-go-v2/service/applicationautoscaling/types"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

type scalingReader struct {
	targets  []types.ScalableTarget
	policies []types.ScalingPolicy
	token    *string
	fail     error
	calls    []types.ServiceNamespace
}

func (r *scalingReader) DescribeScalableTargets(_ context.Context, in *applicationautoscaling.DescribeScalableTargetsInput, _ ...func(*applicationautoscaling.Options)) (*applicationautoscaling.DescribeScalableTargetsOutput, error) {
	r.calls = append(r.calls, in.ServiceNamespace)
	out := &applicationautoscaling.DescribeScalableTargetsOutput{NextToken: r.token}
	for _, target := range r.targets {
		if target.ServiceNamespace == in.ServiceNamespace {
			out.ScalableTargets = append(out.ScalableTargets, target)
		}
	}
	return out, r.fail
}

func (r *scalingReader) DescribeScalingPolicies(_ context.Context, in *applicationautoscaling.DescribeScalingPoliciesInput, _ ...func(*applicationautoscaling.Options)) (*applicationautoscaling.DescribeScalingPoliciesOutput, error) {
	out := &applicationautoscaling.DescribeScalingPoliciesOutput{}
	for _, policy := range r.policies {
		if policy.ServiceNamespace == in.ServiceNamespace {
			out.ScalingPolicies = append(out.ScalingPolicies, policy)
		}
	}
	return out, r.fail
}

func tableTarget(resource string, dimension types.ScalableDimension) types.ScalableTarget {
	return types.ScalableTarget{ServiceNamespace: types.ServiceNamespaceDynamodb, ResourceId: aws.String(resource), ScalableDimension: dimension}
}

func TestAppAutoscalingImportIDs(t *testing.T) {
	policy := func(namespace types.ServiceNamespace, resource string, dimension types.ScalableDimension, name string) types.ScalingPolicy {
		return types.ScalingPolicy{ServiceNamespace: namespace, ResourceId: aws.String(resource), ScalableDimension: dimension, PolicyName: aws.String(name)}
	}
	reader := &scalingReader{
		targets: []types.ScalableTarget{
			tableTarget("table/events", types.ScalableDimensionDynamoDBTableReadCapacityUnits),
			tableTarget("table/events", types.ScalableDimensionDynamoDBTableWriteCapacityUnits),
		},
		policies: []types.ScalingPolicy{
			policy(types.ServiceNamespaceDynamodb, "table/events", types.ScalableDimensionDynamoDBTableReadCapacityUnits, "read:table/events"),
			policy(types.ServiceNamespaceEcs, "service/web/api", types.ScalableDimensionECSServiceDesiredCount, "cpu"),
			policy(types.ServiceNamespaceEcs, "service/web/api", types.ScalableDimensionECSServiceDesiredCount, "team/memory"),
		},
	}
	g := &AppAutoscalingGenerator{}
	if err := g.discover(reader); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{ // ID to whether the provider can import it
		"dynamodb/table/events/dynamodb:table:ReadCapacityUnits":                   true,
		"dynamodb/table/events/dynamodb:table:WriteCapacityUnits":                  true,
		"dynamodb/table/events/dynamodb:table:ReadCapacityUnits/read:table/events": true,
		"ecs/service/web/api/ecs:service:DesiredCount/cpu":                         true,
		"ecs/service/web/api/ecs:service:DesiredCount/team/memory":                 false,
	}
	if len(g.Resources) != len(want) {
		t.Fatalf("found %d resources, want %d", len(g.Resources), len(want))
	}
	for _, r := range g.Resources {
		importable, ok := want[r.InstanceState.ID]
		if first := r.InstanceState.Meta[tfcompat.MetaKeyImportBeforeRead] == true; !ok || first != importable {
			t.Errorf("%s: import first = %t", r.InstanceState.ID, first)
		}
	}

	// The complete ID selects the policy. It then needs its native ID for
	// the read, because the importer cannot parse the name.
	selected := &AppAutoscalingGenerator{}
	if err := selected.ParseFilters([]string{"Type=appautoscaling_policy;Name=id;Value='ecs/service/web/api/ecs:service:DesiredCount/team/memory'"}); err != nil {
		t.Fatal(err)
	}
	if err := selected.discover(reader); err != nil {
		t.Fatal(err)
	}
	selected.InitialCleanup()
	if len(selected.Resources) != 1 || selected.Resources[0].InstanceState.ID != "team/memory" {
		t.Fatalf("wrong policy selection: %v", selected.Resources)
	}

	// Both capacity targets become "table/events" after refresh.
	if err := g.ParseFilters([]string{"Type=appautoscaling_target;Name=min_capacity;Value=1"}); err != nil {
		t.Fatal(err)
	}
	g.Resources = g.Resources[:2]
	for _, r := range g.Resources {
		r.InstanceState.ID = "table/events"
		r.InstanceState.Attributes["min_capacity"] = "1"
	}
	if g.PostRefreshCleanup(); len(g.Resources) != 2 {
		t.Fatalf("kept %d of 2 capacity targets", len(g.Resources))
	}
}

func TestAppAutoscalingDiscoveryErrors(t *testing.T) {
	denied := errors.New("denied")
	if err := new(AppAutoscalingGenerator).discover(&scalingReader{fail: denied}); !errors.Is(err, denied) {
		t.Errorf("got %v, want denied", err)
	}
	if err := new(AppAutoscalingGenerator).discover(&scalingReader{token: aws.String("again")}); err == nil {
		t.Error("repeated token did not fail discovery")
	}
	g := &AppAutoscalingGenerator{}
	if err := g.ParseFilters([]string{"Type=appautoscaling_target;Name=service_namespace;Value=ecs"}); err != nil {
		t.Fatal(err)
	}
	reader := &scalingReader{}
	if err := g.discover(reader); err != nil || len(reader.calls) != 1 || reader.calls[0] != types.ServiceNamespaceEcs {
		t.Errorf("namespace filter read %v: %v", reader.calls, err)
	}
}
