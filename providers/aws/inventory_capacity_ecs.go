//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func inventoryCapacityProviders(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ecsSDKReader)(ecs.NewFromConfig(cfg))
	// Regional discovery includes unassociated ASG providers. Cluster queries
	// also return Managed Instances and can repeat a shared ASG provider.
	rows := make(map[string]int)
	read := func(cluster *string, clusterARN string) error {
		seen := computeSeen{}
		return inventoryPages(ctx, c, func(token *string) (*string, error) {
			p, err := client.DescribeCapacityProviders(ctx, &ecs.DescribeCapacityProvidersInput{Cluster: cluster, NextToken: token})
			if err != nil {
				return nil, err
			}
			if p.CapacityProviders == nil || len(p.Failures) != 0 {
				return nil, errComputeMetadata
			}
			for i := range p.CapacityProviders {
				v := &p.CapacityProviders[i]
				name := aws.ToString(v.Name)
				if name == "FARGATE" || name == "FARGATE_SPOT" {
					continue
				}
				id := aws.ToString(v.CapacityProviderArn)
				path, ok := strings.CutPrefix(computeARN(id, "ecs", cfg.Region, account), "capacity-provider/")
				parent, child, scoped := strings.Cut(path, "/")
				if !ok || !seen.first(id) || !computeID(c.Type, id) || !ecsInventoryName.MatchString(name) || v.Status == "" ||
					scoped && (child != name || cluster != nil && parent != *cluster) || !scoped && path != name {
					return nil, errComputeMetadata
				}
				if reported := aws.ToString(v.Cluster); reported != "" && cluster != nil && reported != *cluster && reported != clusterARN {
					return nil, errComputeMetadata
				}
				index, exists := rows[id]
				if !exists {
					r := inventory.Resource{ID: id, Name: name, Ownership: "unknown", Config: map[string]string{"status": string(v.Status)}}
					if err := capacityLinks(&r, v, cfg.Region, account); err != nil {
						return nil, err
					}
					index = len(c.Resources)
					rows[id] = index
					c.Resources = append(c.Resources, r)
				}
				if cluster != nil {
					computeLinks(&c.Resources[index], "cluster", "aws_ecs_cluster", clusterARN)
				}
			}
			return p.NextToken, nil
		})
	}
	if err := read(nil, ""); err != nil {
		return err
	}
	return computeNames(ctx, c, func(token *string) ([]string, *string, error) {
		p, err := client.ListClusters(ctx, &ecs.ListClustersInput{NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return p.ClusterArns, p.NextToken, nil
	}, func(id string) error {
		name, ok := strings.CutPrefix(computeARN(id, "ecs", cfg.Region, account), "cluster/")
		if !ok || !ecsInventoryName.MatchString(name) {
			return errComputeMetadata
		}
		return read(&name, id)
	})
}

func capacityLinks(r *inventory.Resource, v *ecstypes.CapacityProvider, region, account string) error {
	if group := v.AutoScalingGroupProvider; group != nil {
		resource, ok := strings.CutPrefix(computeARN(aws.ToString(group.AutoScalingGroupArn), "autoscaling", region, account), "autoScalingGroup:")
		uid, name, found := strings.Cut(resource, ":autoScalingGroupName/")
		if !ok || !found || uid == "" || strings.Contains(uid, ":") || !computeID("aws_autoscaling_group", name) || v.ManagedInstancesProvider != nil {
			return errComputeMetadata
		}
		computeLinks(r, "backing-group", "aws_autoscaling_group", name)
		inventory.SetOptional(r.Config, "managed_termination_protection", string(group.ManagedTerminationProtection), false)
		if scaling := group.ManagedScaling; scaling != nil {
			inventory.SetOptional(r.Config, "managed_scaling", string(scaling.Status), false)
			dataInt(r.Config, "managed_scaling_target_capacity", scaling.TargetCapacity, scaling.Status == ecstypes.ManagedScalingStatusDisabled)
		}
		return nil
	}
	// These settings belong to a provider backed by an Auto Scaling group.
	for _, field := range []string{"managed_termination_protection", "managed_scaling", "managed_scaling_target_capacity"} {
		r.Config[field] = inventory.NotSet
	}
	managed := v.ManagedInstancesProvider
	if managed == nil || managed.InstanceLaunchTemplate == nil {
		return errComputeMetadata
	}
	role, err := computePrincipal("infrastructure-role", aws.ToString(managed.InfrastructureRoleArn), region, account)
	if err != nil {
		return err
	}
	template := managed.InstanceLaunchTemplate
	profile, err := arn.Parse(aws.ToString(template.Ec2InstanceProfileArn))
	path, ok := strings.CutPrefix(profile.Resource, "instance-profile/")
	name := arnLastSegment(path, "/")
	if err != nil || profile.Partition != inventory.AWSPartition(region) || profile.Service != "iam" || profile.Region != "" ||
		profile.AccountID != account || !ok || !computeID("aws_iam_instance_profile", name) {
		return errComputeMetadata
	}
	r.Links = append(r.Links, role, inventory.Link{Relation: "instance-profile", Type: "aws_iam_instance_profile", Region: "global", Account: account, ID: name})
	if network := template.NetworkConfiguration; network != nil {
		computeLinks(r, "subnet", "aws_subnet", network.Subnets...)
		computeLinks(r, "security-group", "aws_security_group", network.SecurityGroups...)
	}
	return nil
}
