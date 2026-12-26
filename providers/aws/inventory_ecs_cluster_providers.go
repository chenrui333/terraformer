//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_ecs_cluster_capacity_providers", "ecs:ListClusters", inventoryClusterProviders)
}

// Every live cluster has an observation, even without a capacity provider: the
// Terraform resource can also manage an empty association.
func inventoryClusterProviders(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ecsSDKReader)(ecs.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListClusters(ctx, &ecs.ListClustersInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.ClusterArns == nil {
			return nil, errComputeMetadata
		}
		if len(p.ClusterArns) == 0 {
			return p.NextToken, nil
		}
		names := make(map[string]string, len(p.ClusterArns))
		for _, id := range p.ClusterArns {
			name, ok := strings.CutPrefix(computeARN(id, "ecs", cfg.Region, account), "cluster/")
			if !ok || !ecsInventoryName.MatchString(name) || !seen.first(id) {
				return nil, errComputeMetadata
			}
			names[id] = name
		}
		// A page holds no more clusters than one description accepts. Include
		// is omitted: it adds settings, logging configuration and tags.
		out, err := client.DescribeClusters(ctx, &ecs.DescribeClustersInput{Clusters: p.ClusterArns})
		if err != nil {
			c.Status = inventory.Incomplete
			return nil, err
		}
		for i := range out.Clusters {
			v := &out.Clusters[i]
			id := aws.ToString(v.ClusterArn)
			name, ok := names[id]
			if !ok || aws.ToString(v.ClusterName) != name || aws.ToString(v.Status) == "" {
				c.Status = inventory.Incomplete
				continue
			}
			delete(names, id)
			if *v.Status == "INACTIVE" {
				continue // Deleted since the listing.
			}
			r := inventory.Resource{ID: name, Name: name, Ownership: "unknown", Config: map[string]string{}}
			computeStatus(&r, *v.Status)
			computeLinks(&r, "cluster", "aws_ecs_cluster", id)
			inventory.SetOptional(r.Config, "capacity_providers", dataSet(v.CapacityProviders), v.CapacityProviders != nil && len(v.CapacityProviders) == 0)
			strategy := make([]string, len(v.DefaultCapacityProviderStrategy))
			for n, item := range v.DefaultCapacityProviderStrategy {
				if provider := aws.ToString(item.CapacityProvider); provider != "" {
					strategy[n] = fmt.Sprintf("%s:base=%d:weight=%d", provider, item.Base, item.Weight)
				}
			}
			inventory.SetOptional(r.Config, "default_capacity_provider_strategy", dataSet(strategy), v.DefaultCapacityProviderStrategy != nil && len(strategy) == 0)
			err := clusterProviderLinks(ctx, client, c, &r, v.CapacityProviders, cfg.Region, account)
			if err != nil || v.CapacityProviders == nil {
				c.Status = inventory.Incomplete
			}
			c.Resources = append(c.Resources, r)
			// The names are known, and later clusters have their own read.
			if err != nil && (ctx.Err() != nil || awsCredentialRefreshFailed(err)) {
				return nil, err
			}
		}
		if len(names) != 0 || len(out.Failures) != 0 {
			c.Status = inventory.Incomplete
		}
		return p.NextToken, nil
	})
}

// A cluster reports only the short names of its providers. Names do not tell
// whether an ARN includes the cluster, so read the ARNs instead of guessing.
func clusterProviderLinks(ctx context.Context, client *ecsSDKReader, c *inventory.Collection, r *inventory.Resource, names []string, region, account string) error {
	wanted := make(map[string]bool)
	for _, name := range names {
		// AWS owns these two.
		if name != "FARGATE" && name != "FARGATE_SPOT" {
			wanted[name] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	err := inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeCapacityProviders(ctx, &ecs.DescribeCapacityProvidersInput{Cluster: &r.ID, NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.CapacityProviders == nil || len(p.Failures) != 0 {
			return nil, errComputeMetadata
		}
		for i := range p.CapacityProviders {
			name, id := aws.ToString(p.CapacityProviders[i].Name), aws.ToString(p.CapacityProviders[i].CapacityProviderArn)
			if !wanted[name] {
				continue
			}
			path := computeARN(id, "ecs", region, account)
			if !computeID("aws_ecs_capacity_provider", id) || path != "capacity-provider/"+name && path != "capacity-provider/"+r.ID+"/"+name {
				return nil, errComputeMetadata
			}
			delete(wanted, name)
			computeLinks(r, "capacity-provider", "aws_ecs_capacity_provider", id)
		}
		return p.NextToken, nil
	})
	if err == nil && len(wanted) != 0 {
		c.Status = inventory.Incomplete
	}
	return err
}
