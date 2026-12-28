//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_eks_fargate_profile", "eks:ListClusters", inventoryFargateProfiles)
	registerInventory("aws_autoscaling_policy", "autoscaling:DescribePolicies", inventoryScalingPolicies)
	registerInventory("aws_ec2_fleet", "ec2:DescribeFleets", inventoryEC2Fleets)
	registerInventory("aws_ecr_replication_configuration", "ecr:DescribeRegistry", inventoryReplication)
	registerInventory("aws_ecs_capacity_provider", "ecs:DescribeCapacityProviders", inventoryCapacityProviders)
}

func inventoryFargateProfiles(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*eksSDKReader)(eks.NewFromConfig(cfg))
	return computeNames(ctx, c, func(token *string) ([]string, *string, error) {
		p, err := client.ListClusters(ctx, &eks.ListClustersInput{NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return p.Clusters, p.NextToken, nil
	}, func(cluster string) error {
		if !computeID("aws_eks_cluster", cluster) {
			return errComputeMetadata
		}
		return computeNames(ctx, c, func(token *string) ([]string, *string, error) {
			p, err := client.ListFargateProfiles(ctx, &eks.ListFargateProfilesInput{ClusterName: &cluster, NextToken: token})
			if err != nil {
				return nil, nil, err
			}
			return p.FargateProfileNames, p.NextToken, nil
		}, func(name string) error {
			id := cluster + ":" + name
			if !computeID(c.Type, id) {
				return errComputeMetadata
			}
			p, err := client.DescribeFargateProfile(ctx, &eks.DescribeFargateProfileInput{ClusterName: &cluster, FargateProfileName: &name})
			if err != nil {
				return err
			}
			v := p.FargateProfile
			if v == nil || aws.ToString(v.ClusterName) != cluster || aws.ToString(v.FargateProfileName) != name ||
				!computeChild(computeARN(aws.ToString(v.FargateProfileArn), "eks", cfg.Region, account), "fargateprofile/"+cluster+"/"+name+"/") {
				return errComputeMetadata
			}
			role, err := computePrincipal("execution-role", aws.ToString(v.PodExecutionRoleArn), cfg.Region, account)
			if err != nil {
				return err
			}
			// Namespaces select pods. Labels are arbitrary text and stay out.
			namespaces := make([]string, len(v.Selectors))
			for i, selector := range v.Selectors {
				namespaces[i] = aws.ToString(selector.Namespace)
			}
			config := map[string]string{}
			inventory.SetOptional(config, "namespaces", dataSet(namespaces), false)
			r := addObservation(c, account, id, name, account, false, config)
			r.VetControllers(v.Tags)
			computeStatus(r, string(v.Status))
			r.Links = append(r.Links, role)
			computeLinks(r, "cluster", "aws_eks_cluster", cluster)
			computeLinks(r, "subnet", "aws_subnet", v.Subnets...)
			return nil
		})
	})
}

func inventoryScalingPolicies(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*autoscalingSDKReader)(autoscaling.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribePolicies(ctx, &autoscaling.DescribePoliciesInput{NextToken: token, IncludeManagedResources: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.ScalingPolicies == nil {
			return nil, errComputeMetadata
		}
		for _, v := range p.ScalingPolicies {
			id, name, group := aws.ToString(v.PolicyARN), aws.ToString(v.PolicyName), aws.ToString(v.AutoScalingGroupName)
			resource, ok := strings.CutPrefix(computeARN(id, "autoscaling", cfg.Region, account), "scalingPolicy:")
			uid, path, found := strings.Cut(resource, ":autoScalingGroupName/")
			if !ok || !found || uid == "" || strings.Contains(uid, ":") || path != group+":policyName/"+name ||
				!computeID("aws_autoscaling_group", group) || !computeID("aws_autoscaling_group", name) || !seen.first(id) {
				return nil, errComputeMetadata
			}
			r := inventory.Resource{ID: id, Name: name, Ownership: "unknown", Config: make(map[string]string)}
			if v.PolicyType != nil {
				r.Config["policy_type"] = *v.PolicyType
			}
			dataBool(r.Config, "enabled", v.Enabled)
			// Target tracking and predictive policies compute their adjustments.
			kind := aws.ToString(v.PolicyType)
			tracking := kind == "TargetTrackingScaling"
			inventory.SetOptional(r.Config, "adjustment_type", aws.ToString(v.AdjustmentType), tracking || kind == "PredictiveScaling")
			var target *float64
			if v.TargetTrackingConfiguration != nil {
				target = v.TargetTrackingConfiguration.TargetValue
			}
			dataFloat(r.Config, "target_value", target, kind != "" && !tracking)
			computeLinks(&r, "group", "aws_autoscaling_group", group)
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}

func inventoryEC2Fleets(ctx context.Context, cfg aws.Config, _ string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeFleets(ctx, &ec2.DescribeFleetsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Fleets == nil {
			return nil, errComputeMetadata
		}
		for i := range p.Fleets {
			v := &p.Fleets[i]
			id := aws.ToString(v.FleetId)
			if !computeID(c.Type, id) || !seen.first(id) || v.FleetState == "" || v.Type == "" {
				return nil, errComputeMetadata
			}
			// EC2 retains deleted fleets in DescribeFleets for 48 hours.
			if v.FleetState == "deleted" || v.FleetState == "deleted_running" || v.FleetState == "deleted_terminating" {
				continue
			}
			r := inventory.Resource{ID: id, Ownership: "unknown", Config: map[string]string{"type": string(v.Type), "state": string(v.FleetState)}}
			if len(v.LaunchTemplateConfigs) == 0 {
				return nil, errComputeMetadata
			}
			for _, lt := range v.LaunchTemplateConfigs {
				spec := lt.LaunchTemplateSpecification
				if spec == nil {
					return nil, errComputeMetadata
				}
				templateID := aws.ToString(spec.LaunchTemplateId)
				if templateID == "" && strings.TrimSpace(aws.ToString(spec.LaunchTemplateName)) != "" {
					// A name alone cannot establish the template's inventory ID.
					c.Status = inventory.Incomplete
					continue
				}
				if !computeID("aws_launch_template", templateID) {
					return nil, errComputeMetadata
				}
				computeLinks(&r, "launch-template", "aws_launch_template", templateID)
			}
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}

func inventoryReplication(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ecrSDKReader)(ecr.NewFromConfig(cfg))
	p, err := client.DescribeRegistry(ctx, &ecr.DescribeRegistryInput{})
	if err != nil {
		return err
	}
	if aws.ToString(p.RegistryId) != account || p.ReplicationConfiguration == nil || p.ReplicationConfiguration.Rules == nil {
		return errComputeMetadata
	}
	rules := p.ReplicationConfiguration.Rules
	if len(rules) == 0 {
		return nil
	}
	var destinations []string
	for _, rule := range rules {
		if len(rule.Destinations) == 0 {
			return errComputeMetadata
		}
		for _, d := range rule.Destinations {
			registry, region := aws.ToString(d.RegistryId), aws.ToString(d.Region)
			if !accountNumber.MatchString(registry) || inventory.AWSPartition(region) != inventory.AWSPartition(cfg.Region) {
				return errComputeMetadata
			}
			destinations = append(destinations, registry+":"+region)
		}
	}
	slices.Sort(destinations)
	addObservation(c, account, account, account, account, false, map[string]string{
		"rule_count":   strconv.Itoa(len(rules)),
		"destinations": strings.Join(slices.Compact(destinations), ","),
	})
	return nil
}
