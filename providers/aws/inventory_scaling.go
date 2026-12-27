// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/applicationautoscaling"
	"github.com/aws/aws-sdk-go-v2/service/applicationautoscaling/types"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_appautoscaling_target", "application-autoscaling:DescribeScalableTargets", inventoryScaling)
	registerInventory("aws_appautoscaling_policy", "application-autoscaling:DescribeScalingPolicies", inventoryScaling)
}

// The service lists targets and policies only per namespace.
func inventoryScaling(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*applicationautoscalingSDKReader)(applicationautoscaling.NewFromConfig(cfg))
	seen := computeSeen{}
	for i, namespace := range types.ServiceNamespace("").Values() {
		err := inventoryPages(ctx, c, func(token *string) (*string, error) {
			if c.Type == "aws_appautoscaling_target" {
				p, err := client.DescribeScalableTargets(ctx, &applicationautoscaling.DescribeScalableTargetsInput{ServiceNamespace: namespace, NextToken: token})
				if err != nil {
					return nil, err
				}
				if p.ScalableTargets == nil {
					return nil, errComputeMetadata
				}
				for n := range p.ScalableTargets {
					v := &p.ScalableTargets[n]
					fields := map[string]string{}
					// Predicted capacity changes at run time and is not recorded.
					dataInt(fields, "min_capacity", v.MinCapacity, false)
					dataInt(fields, "max_capacity", v.MaxCapacity, false)
					if s := v.SuspendedState; s != nil {
						dataBool(fields, "dynamic_scaling_in_suspended", s.DynamicScalingInSuspended)
						dataBool(fields, "dynamic_scaling_out_suspended", s.DynamicScalingOutSuspended)
						dataBool(fields, "scheduled_scaling_suspended", s.ScheduledScalingSuspended)
					}
					ok := v.ServiceNamespace == namespace && strings.HasPrefix(computeARN(aws.ToString(v.ScalableTargetARN), "application-autoscaling", cfg.Region, account), "scalable-target/")
					r := scalingItem(c, seen, account, appAutoscalingImportID(namespace, aws.ToString(v.ResourceId), v.ScalableDimension), ok, fields)
					scalingLink(r, namespace, aws.ToString(v.ResourceId), cfg.Region, account)
				}
				return p.NextToken, nil
			}
			p, err := client.DescribeScalingPolicies(ctx, &applicationautoscaling.DescribeScalingPoliciesInput{ServiceNamespace: namespace, NextToken: token})
			if err != nil {
				return nil, err
			}
			if p.ScalingPolicies == nil {
				return nil, errComputeMetadata
			}
			for n := range p.ScalingPolicies {
				v := &p.ScalingPolicies[n]
				resource, name := aws.ToString(v.ResourceId), aws.ToString(v.PolicyName)
				ok := v.ServiceNamespace == namespace && name != "" && strings.HasSuffix(computeARN(aws.ToString(v.PolicyARN), "autoscaling", cfg.Region, account), ":resource/"+string(namespace)+"/"+resource+":policyName/"+name)
				r := scalingItem(c, seen, account, appAutoscalingImportID(namespace, resource, v.ScalableDimension, name), ok, scalingPolicyFields(v))
				if r != nil {
					computeLinks(r, "target", "aws_appautoscaling_target", appAutoscalingImportID(namespace, resource, v.ScalableDimension))
				}
			}
			return p.NextToken, nil
		})
		if err != nil {
			if i != 0 {
				c.Status = inventory.Incomplete
			}
			return err
		}
	}
	return nil
}

func scalingItem(c *inventory.Collection, seen computeSeen, account, id string, ok bool, fields map[string]string) *inventory.Resource {
	if !ok || !computeID(c.Type, id) || !seen.first(id) {
		c.Status = inventory.Incomplete
		return nil
	}
	return addObservation(c, account, id, "", account, false, fields)
}

// Metric names and dimensions stay out. A setting of the other kind of policy
// is not set.
func scalingPolicyFields(v *types.ScalingPolicy) map[string]string {
	fields := map[string]string{}
	inventory.SetOptional(fields, "policy_type", string(v.PolicyType), false)
	var tracking types.TargetTrackingScalingPolicyConfiguration
	if v.TargetTrackingScalingPolicyConfiguration != nil {
		tracking = *v.TargetTrackingScalingPolicyConfiguration
	}
	var step types.StepScalingPolicyConfiguration
	if v.StepScalingPolicyConfiguration != nil {
		step = *v.StepScalingPolicyConfiguration
	}
	tracks, steps := v.PolicyType == types.PolicyTypeTargetTrackingScaling, v.PolicyType == types.PolicyTypeStepScaling
	other := v.PolicyType != "" && !tracks
	dataFloat(fields, "target_value", tracking.TargetValue, other)
	if tracking.DisableScaleIn != nil {
		dataBool(fields, "disable_scale_in", tracking.DisableScaleIn)
	} else {
		inventory.SetOptional(fields, "disable_scale_in", "", other)
	}
	// AWS chooses a cooldown for the namespace when none is configured.
	dataInt(fields, "scale_in_cooldown", tracking.ScaleInCooldown, other || v.TargetTrackingScalingPolicyConfiguration != nil)
	dataInt(fields, "scale_out_cooldown", tracking.ScaleOutCooldown, other || v.TargetTrackingScalingPolicyConfiguration != nil)
	inventory.SetOptional(fields, "adjustment_type", string(step.AdjustmentType), v.PolicyType != "" && !steps)
	inventory.SetOptional(fields, "metric_aggregation_type", string(step.MetricAggregationType), v.PolicyType != "" && !steps)
	return fields
}

// scalingLink joins the resource IDs that name exactly one inventory type.
func scalingLink(r *inventory.Resource, namespace types.ServiceNamespace, resource, region, account string) {
	if r == nil {
		return
	}
	kind, id := "", ""
	switch namespace {
	case types.ServiceNamespaceEcs:
		kind, id = "aws_ecs_service", "arn:"+inventory.AWSPartition(region)+":ecs:"+region+":"+account+":"+resource
	case types.ServiceNamespaceDynamodb:
		kind = "aws_dynamodb_table"
		id, _, _ = strings.Cut(strings.TrimPrefix(resource, "table/"), "/index/")
	case types.ServiceNamespaceRds:
		kind, id = "aws_rds_cluster", strings.TrimPrefix(resource, "cluster:")
	case types.ServiceNamespaceElasticache:
		kind, id = "aws_elasticache_replication_group", strings.TrimPrefix(resource, "replication-group/")
	case types.ServiceNamespaceEc2:
		kind, id = "aws_ec2_fleet", strings.TrimPrefix(resource, "fleet/")
	}
	if kind != "" && computeID(kind, id) {
		computeLinks(r, "scales", kind, id)
	}
}
