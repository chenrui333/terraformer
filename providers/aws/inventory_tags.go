// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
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
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// InventoryWithManagers also looks for other managers of each object. It reads
// the tags of types whose list response has none, with a request for each
// object, and the resources of every CloudFormation stack in the region.
func InventoryWithManagers(ctx context.Context, profile, region string, kinds []string, schema int) (inventory.Snapshot, error) {
	if schema != inventory.Version && schema != inventory.Version2 {
		return inventory.Snapshot{}, errors.New("unsupported inventory schema")
	}
	if region == "global" {
		return inventory.Snapshot{}, errors.New("--inspect-managers requires a region: stacks and the tags of global types are not read")
	}
	return inventoryWithVersion(ctx, profile, region, kinds, schema, inventoryManagers())
}

// A response without its tag list does not show that an object has no tags.
var errMissingTags = errors.New("the response has no tag list")

var errNotActive = errors.New("the object is no longer active")

// inventoryTagRead returns all tags of an object, by its inventory key.
type inventoryTagRead func(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error)

var inventoryTagReads = map[string]inventoryTagRead{
	"aws_s3_bucket":                   bucketTags,
	"aws_ecs_cluster":                 ecsClusterTags,
	"aws_ecs_capacity_provider":       ecsCapacityProviderTags,
	"aws_backup_vault":                backupTags("backup-vault:"),
	"aws_backup_plan":                 backupTags("backup-plan:"),
	"aws_db_parameter_group":          parameterGroupTags("pg:"),
	"aws_rds_cluster_parameter_group": parameterGroupTags("cluster-pg:"),
	"aws_cloudwatch_event_bus":        eventTags("event-bus/"),
	"aws_cloudwatch_event_rule":       eventTags("rule/"),
	"aws_scheduler_schedule_group":    scheduleGroupTags,

	"aws_eks_addon":                             addonTags,
	"aws_eks_identity_provider_config":          identityProviderTags,
	"aws_lambda_event_source_mapping":           eventSourceTags,
	"aws_route53_resolver_firewall_domain_list": resolverTags("firewall-domain-list/"),
	"aws_route53_resolver_firewall_rule_group":  resolverTags("firewall-rule-group/"),
	"aws_route53_resolver_query_log_config":     resolverTags("resolver-query-log-config/"),
	"aws_db_proxy":                              proxyTags,
	"aws_db_proxy_endpoint":                     proxyEndpointTags,
	"aws_dms_replication_subnet_group":          replicationSubnetTags,
	"aws_sfn_state_machine":                     stateMachineTags,
}

// inventoryManagers looks for the managers of all collections of one scan.
func inventoryManagers() inventoryRead {
	stacks := inspectStacks()
	return func(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
		if err := inventoryTags(ctx, cfg, account, c); err != nil {
			return err
		}
		if err := inventorySecretDetails(ctx, cfg, c); err != nil {
			return err
		}
		if err := inventoryRuleCreators(ctx, cfg, account, c); err != nil {
			return err
		}
		return stacks(ctx, cfg, account, c)
	}
}

// inventoryRuleCreators finds the rules that another account put on a bus of
// this one. The ARN and the list name only this account, and a stack of the
// other account can manage the rule.
func inventoryRuleCreators(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	if c.Type != "aws_cloudwatch_event_rule" {
		return nil
	}
	client := cloudwatchevents.NewFromConfig(cfg)
	for i := range c.Resources {
		r := &c.Resources[i]
		if r.Ownership != "account" {
			continue
		}
		bus := defaultEventBusName
		if n := strings.LastIndexByte(r.ID, '/'); n >= 0 {
			bus = r.ID[:n]
		}
		out, err := client.DescribeRule(ctx, &cloudwatchevents.DescribeRuleInput{Name: &r.Name, EventBusName: &bus})
		if err == nil && computeARN(aws.ToString(out.Arn), "events", cfg.Region, account) != "rule/"+r.ID {
			err = errMessagingMetadata
		}
		if err != nil {
			c.Status = inventory.Incomplete
			return err
		}
		switch creator := aws.ToString(out.CreatedBy); {
		case aws.ToString(out.ManagedBy) != "":
			r.Ownership, r.Evidence = "external", []string{"provider-managed"}
		case creator == "":
			r.Ownership, r.Evidence = "unknown", []string{"creator-unverified"}
		case creator != account:
			r.Ownership, r.Evidence = "external", []string{"foreign-creator"}
		}
	}
	return nil
}

// inventorySecretDetails finds the secrets that replicate one of another
// account, which only that account can change. ListSecrets does not say so, and
// its answer can be minutes old, so all other reasons against a proposal count
// here too.
func inventorySecretDetails(ctx context.Context, cfg aws.Config, c *inventory.Collection) error {
	if c.Type != "aws_secretsmanager_secret" {
		return nil
	}
	client := secretsmanager.NewFromConfig(cfg)
	for i := range c.Resources {
		r := &c.Resources[i]
		if r.Ownership != "account" {
			continue
		}
		out, err := client.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: &r.ID})
		if err == nil && aws.ToString(out.ARN) != r.ID {
			err = errIdentityMetadata
		}
		if err != nil {
			c.Status = inventory.Incomplete
			return err
		}
		primary := aws.ToString(out.PrimaryRegion)
		switch {
		case out.CrossAccountPrimary != nil:
			r.Ownership, r.Evidence = "external", []string{"cross-account-replica"}
		case aws.ToString(out.OwningService) != "":
			r.Ownership, r.Evidence = "external", []string{"provider-managed"}
		case primary != "" && primary != cfg.Region:
			r.Ownership, r.Evidence = "external", []string{"regional-replica"}
		default:
			r.VetControllersAgain(secretTagMap(out.Tags))
			if out.DeletedDate != nil && r.Ownership == "account" {
				r.Ownership, r.Evidence = "unknown", []string{"pending-deletion"}
			}
		}
	}
	return nil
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
		unowned := tagReadProvesOwner[c.Type] && r.Ownership == "unknown" && len(r.Evidence) == 0
		if r.Ownership != "account" && !unowned {
			continue
		}
		//listcheck:allow error an inactive object keeps no owner, and other errors return
		tags, err := read(ctx, cfg, account, r.ID)
		if errors.Is(err, errNotActive) {
			networkNotReady(r, false)
			continue
		}
		if err != nil {
			return err
		}
		if tags == nil {
			return errMissingTags
		}
		if unowned {
			r.Ownership, r.Evidence = "account", []string{"caller-account"}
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
			return map[string]string{}, nil
		}
		return nil, err
	}
	return tagMap(out.TagSet, func(t *s3types.Tag) (*string, *string) { return t.Key, t.Value }), nil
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
	// ECS also describes a cluster for a while after its deletion.
	if aws.ToString(out.Clusters[0].Status) != "ACTIVE" {
		return nil, errNotActive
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
	// A provider stays active until its deletion ends.
	provider := &out.CapacityProviders[0]
	if provider.Status != ecstypes.CapacityProviderStatusActive || provider.UpdateStatus == ecstypes.CapacityProviderUpdateStatusDeleteInProgress || provider.UpdateStatus == ecstypes.CapacityProviderUpdateStatusDeleteComplete {
		return nil, errNotActive
	}
	return ecsTags(provider.Tags), nil
}

func backupTags(prefix string) inventoryTagRead {
	return func(ctx context.Context, cfg aws.Config, account, id string) (map[string]string, error) {
		client := (*backupSDKReader)(backup.NewFromConfig(cfg))
		return tagPages(func(token *string) (map[string]string, *string, error) {
			out, err := client.ListTags(ctx, &backup.ListTagsInput{ResourceArn: inventoryARN(cfg, "backup", account, prefix+id), NextToken: token})
			if err != nil {
				return nil, nil, err
			}
			return out.Tags, out.NextToken, nil
		})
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
