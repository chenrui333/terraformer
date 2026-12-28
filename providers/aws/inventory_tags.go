// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchevents"
	eventtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchevents/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedulertypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// InventoryWithTags also reads the tags of types whose list response has none.
// It needs one more permission and request for each object.
func InventoryWithTags(ctx context.Context, profile, region string, kinds []string, schema int) (inventory.Snapshot, error) {
	if schema != inventory.Version && schema != inventory.Version2 {
		return inventory.Snapshot{}, errors.New("unsupported inventory schema")
	}
	if !slices.ContainsFunc(kinds, func(kind string) bool { return inventoryTagReads[kind] != nil }) {
		return inventory.Snapshot{}, errors.New("--inspect-tags requires --types with a type whose tags need their own read; see docs/inventory.md")
	}
	return inventoryWithVersion(ctx, profile, region, kinds, schema, inventoryTags)
}

// inventoryTagRead returns all tags of an object, by its inventory key.
type inventoryTagRead func(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error)

var inventoryTagReads = map[string]inventoryTagRead{
	"aws_s3_bucket":                   bucketTags,
	"aws_sns_topic":                   topicTags,
	"aws_ecs_cluster":                 ecsClusterTags,
	"aws_ecs_capacity_provider":       ecsCapacityProviderTags,
	"aws_backup_vault":                backupTags("backup-vault:"),
	"aws_backup_plan":                 backupTags("backup-plan:"),
	"aws_db_parameter_group":          parameterGroupTags("pg:"),
	"aws_rds_cluster_parameter_group": parameterGroupTags("cluster-pg:"),
	"aws_cloudwatch_event_bus":        eventTags("event-bus/"),
	"aws_cloudwatch_event_rule":       eventTags("rule/"),
	"aws_scheduler_schedule_group":    scheduleGroupTags,
}

// inventoryTags fails the whole collection if one read fails: a proposal must
// not depend on which objects happened to be readable.
func inventoryTags(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	read := inventoryTagReads[c.Type]
	if read == nil {
		return nil
	}
	for i := range c.Resources {
		r := &c.Resources[i]
		// The ARN of a provider names the account, but its list has no tags to
		// show whether ECS manages it.
		if c.Type == "aws_ecs_capacity_provider" && r.Ownership == "unknown" && len(r.Evidence) == 0 && r.Config["status"] == string(ecstypes.CapacityProviderStatusActive) {
			r.Ownership, r.Evidence = "account", []string{"caller-account"}
		}
		if r.Ownership != "account" {
			continue
		}
		tags, err := read(ctx, cfg, account, r.ID)
		if err != nil {
			return err
		}
		if tags == nil {
			// The request asks for nothing but tags, so an empty answer is one.
			tags = map[string]string{}
		}
		r.VetControllers(tags)
	}
	return nil
}

func inventoryARN(cfg aws.Config, service, account, resource string) *string {
	return aws.String("arn:" + inventory.AWSPartition(cfg.Region) + ":" + service + ":" + cfg.Region + ":" + account + ":" + resource)
}

func bucketTags(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
	out, err := s3.NewFromConfig(cfg).GetBucketTagging(ctx, &s3.GetBucketTaggingInput{Bucket: &id, ExpectedBucketOwner: &account})
	if err != nil {
		var api smithy.APIError
		if errors.As(err, &api) && api.ErrorCode() == "NoSuchTagSet" {
			return nil, nil
		}
		return nil, err
	}
	return tagMap(out.TagSet, func(t *s3types.Tag) (*string, *string) { return t.Key, t.Value }), nil
}

func topicTags(ctx context.Context, cfg aws.Config, _, id string) (map[string]string, error) {
	out, err := sns.NewFromConfig(cfg).ListTagsForResource(ctx, &sns.ListTagsForResourceInput{ResourceArn: &id})
	if err != nil {
		return nil, err
	}
	return tagMap(out.Tags, func(t *snstypes.Tag) (*string, *string) { return t.Key, t.Value }), nil
}

func ecsTags(list []ecstypes.Tag) map[string]string {
	return tagMap(list, func(t *ecstypes.Tag) (*string, *string) { return t.Key, t.Value })
}

func ecsClusterTags(ctx context.Context, cfg aws.Config, _, id string) (map[string]string, error) {
	out, err := (*ecsSDKReader)(ecs.NewFromConfig(cfg)).DescribeClusters(ctx, &ecs.DescribeClustersInput{Clusters: []string{id}, Include: []ecstypes.ClusterField{ecstypes.ClusterFieldTags}})
	if err != nil {
		return nil, err
	}
	if len(out.Failures) != 0 || len(out.Clusters) != 1 || aws.ToString(out.Clusters[0].ClusterArn) != id {
		return nil, errComputeMetadata
	}
	return ecsTags(out.Clusters[0].Tags), nil
}

func ecsCapacityProviderTags(ctx context.Context, cfg aws.Config, _, id string) (map[string]string, error) {
	input := &ecs.DescribeCapacityProvidersInput{CapacityProviders: []string{id}, Include: []ecstypes.CapacityProviderField{ecstypes.CapacityProviderFieldTags}}
	out, err := (*ecsSDKReader)(ecs.NewFromConfig(cfg)).DescribeCapacityProviders(ctx, input)
	if err != nil {
		return nil, err
	}
	if len(out.Failures) != 0 || aws.ToString(out.NextToken) != "" || len(out.CapacityProviders) != 1 || aws.ToString(out.CapacityProviders[0].CapacityProviderArn) != id {
		return nil, errComputeMetadata
	}
	return ecsTags(out.CapacityProviders[0].Tags), nil
}

func backupTags(prefix string) inventoryTagRead {
	return func(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
		client := (*backupSDKReader)(backup.NewFromConfig(cfg))
		input := &backup.ListTagsInput{ResourceArn: inventoryARN(cfg, "backup", account, prefix+id)}
		tags := map[string]string{}
		seen := map[string]bool{}
		for {
			out, err := client.ListTags(ctx, input)
			if err != nil {
				return nil, err
			}
			for key, value := range out.Tags {
				tags[key] = value
			}
			next := aws.ToString(out.NextToken)
			if next == "" {
				return tags, nil
			}
			if seen[next] || strings.TrimSpace(next) == "" {
				return nil, errors.New("repeated tag page token")
			}
			seen[next] = true
			input.NextToken = &next
		}
	}
}

func parameterGroupTags(prefix string) inventoryTagRead {
	return func(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
		out, err := (*rdsSDKReader)(rds.NewFromConfig(cfg)).ListTagsForResource(ctx, &rds.ListTagsForResourceInput{ResourceName: inventoryARN(cfg, "rds", account, prefix+id)})
		if err != nil {
			return nil, err
		}
		return rdsTagMap(out.TagList), nil
	}
}

func eventTags(prefix string) inventoryTagRead {
	return func(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
		out, err := cloudwatchevents.NewFromConfig(cfg).ListTagsForResource(ctx, &cloudwatchevents.ListTagsForResourceInput{ResourceARN: inventoryARN(cfg, "events", account, prefix+id)})
		if err != nil {
			return nil, err
		}
		return tagMap(out.Tags, func(t *eventtypes.Tag) (*string, *string) { return t.Key, t.Value }), nil
	}
}

func scheduleGroupTags(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
	out, err := scheduler.NewFromConfig(cfg).ListTagsForResource(ctx, &scheduler.ListTagsForResourceInput{ResourceArn: inventoryARN(cfg, "scheduler", account, "schedule-group/"+id)})
	if err != nil {
		return nil, err
	}
	return tagMap(out.Tags, func(t *schedulertypes.Tag) (*string, *string) { return t.Key, t.Value }), nil
}
