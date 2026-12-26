//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_autoscaling_schedule", "autoscaling:DescribeScheduledActions", inventoryScalingSchedules)
}

// The cluster issuer identifies a possible same-account IAM provider, not
// proof that one exists. Never dereference the issuer or read trust policies.
func eksIssuerLink(issuer, region, account string) (inventory.Link, error) {
	partition := inventory.AWSPartition(region)
	suffix := "amazonaws.com"
	if partition == "aws-cn" {
		suffix = "amazonaws.com.cn"
	}
	path, ok := strings.CutPrefix(issuer, "https://")
	host, id, found := strings.Cut(path, "/id/")
	if !ok || !found || !ecsInventoryName.MatchString(id) || host != "oidc.eks."+region+"."+suffix && host != "oidc-eks."+region+".api.aws" {
		return inventory.Link{}, errComputeMetadata
	}
	return inventory.Link{Relation: "oidc-issuer", Type: "aws_iam_openid_connect_provider", ID: "arn:" + partition + ":iam::" + account + ":oidc-provider/" + path, Region: "global", Account: account, Inferred: true}, nil
}

func inventoryEKSProviders(ctx context.Context, client *eksSDKReader, c *inventory.Collection, cluster string) error {
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListIdentityProviderConfigs(ctx, &eks.ListIdentityProviderConfigsInput{ClusterName: &cluster, NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.IdentityProviderConfigs == nil {
			return nil, errComputeMetadata
		}
		for _, item := range p.IdentityProviderConfigs {
			name := aws.ToString(item.Name)
			id := cluster + ":" + name
			if !strings.EqualFold(aws.ToString(item.Type), "oidc") || !computeID(c.Type, id) || !seen.first(id) {
				return nil, errComputeMetadata
			}
			// An external login config is not the cluster's service-account issuer.
			r := inventory.Resource{ID: id, Name: name, Ownership: "unknown", Config: map[string]string{"type": "oidc"}}
			computeLinks(&r, "cluster", "aws_eks_cluster", cluster)
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}

func inventoryScalingSchedules(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*autoscalingSDKReader)(autoscaling.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeScheduledActions(ctx, &autoscaling.DescribeScheduledActionsInput{NextToken: token, IncludeManagedResources: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.ScheduledUpdateGroupActions == nil {
			return nil, errComputeMetadata
		}
		for _, action := range p.ScheduledUpdateGroupActions {
			id := aws.ToString(action.ScheduledActionARN)
			name, group := aws.ToString(action.ScheduledActionName), aws.ToString(action.AutoScalingGroupName)
			resource, ok := strings.CutPrefix(computeARN(id, "autoscaling", cfg.Region, account), "scheduledUpdateGroupAction:")
			uid, path, found := strings.Cut(resource, ":autoScalingGroupName/")
			if !ok || !found || uid == "" || strings.Contains(uid, ":") || path != group+":scheduledActionName/"+name ||
				!computeID("aws_autoscaling_group", group) || !computeID("aws_autoscaling_group", name) || !seen.first(id) {
				return nil, errComputeMetadata
			}
			// The listing returns the whole action. Anything it omits was not set.
			config := make(map[string]string)
			for key, size := range map[string]*int32{"min_size": action.MinSize, "max_size": action.MaxSize, "desired_capacity": action.DesiredCapacity} {
				config[key] = inventory.NotSet
				if size != nil {
					config[key] = strconv.Itoa(int(*size))
				}
			}
			for key, at := range map[string]*time.Time{"start_time": action.StartTime, "end_time": action.EndTime} {
				config[key] = inventory.NotSet
				if at != nil {
					config[key] = at.UTC().Format(time.RFC3339)
				}
			}
			inventory.SetOptional(config, "recurrence", aws.ToString(action.Recurrence), action.Recurrence == nil)
			inventory.SetOptional(config, "time_zone", aws.ToString(action.TimeZone), action.TimeZone == nil)
			r := inventory.Resource{ID: id, Name: name, Ownership: "unknown", Config: config}
			computeLinks(&r, "group", "aws_autoscaling_group", group)
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}

func ecsDefinitionIdentity(id, region, account string) (string, string, bool) {
	path, ok := strings.CutPrefix(computeARN(id, "ecs", region, account), "task-definition/")
	family, revision, _ := strings.Cut(path, ":")
	rev, err := strconv.Atoi(revision)
	return family, revision, ok && ecsInventoryName.MatchString(family) && err == nil && rev > 0 && strconv.Itoa(rev) == revision
}

// InventoryWithECSConfigLinks opts into incomplete, projected ECS relationship
// reads within the same verified session as the requested direct lists.
func InventoryWithECSConfigLinks(ctx context.Context, profile, region string, kinds []string, schema int) (inventory.Snapshot, error) {
	if schema != inventory.Version && schema != inventory.Version2 {
		return inventory.Snapshot{}, errors.New("unsupported inventory schema")
	}
	if !slices.Contains(kinds, "aws_ecs_service") && !slices.Contains(kinds, "aws_ecs_task_definition") {
		return inventory.Snapshot{}, errors.New("--ecs-config-links requires --types with aws_ecs_service or aws_ecs_task_definition")
	}
	return inventoryWithVersion(ctx, profile, region, kinds, schema, inventoryECSConfigLinks)
}

// AWS Config uses PascalCase fields for ECS. Only join projected relationships
// to live list identities: stale Config rows must never create observations.
func inventoryECSConfigLinks(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var query string
	switch c.Type {
	case "aws_ecs_service":
		query = `SELECT arn, configuration.Cluster, configuration.TaskDefinition WHERE resourceType = 'AWS::ECS::Service'`
	case "aws_ecs_task_definition":
		query = `SELECT arn, configuration.TaskRoleArn, configuration.ExecutionRoleArn WHERE resourceType = 'AWS::ECS::TaskDefinition'`
	default:
		return nil
	}
	// Config recording can lag or be disabled, even on a successful query.
	c.Status = inventory.Incomplete
	live := make(map[string]*inventory.Resource, len(c.Resources))
	for i := range c.Resources {
		r := &c.Resources[i]
		live[r.ID] = r
	}
	client := (*configserviceSDKReader)(configservice.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.SelectResourceConfig(ctx, &configservice.SelectResourceConfigInput{Expression: &query, NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Results == nil {
			return nil, errComputeMetadata
		}
		for _, raw := range p.Results {
			var row struct {
				ARN           string
				Configuration struct{ Cluster, TaskDefinition, TaskRoleArn, ExecutionRoleArn string }
			}
			if json.Unmarshal([]byte(raw), &row) != nil {
				return nil, errComputeMetadata
			}
			v := row.Configuration
			id := row.ARN
			if c.Type == "aws_ecs_service" && !computeID(c.Type, id) {
				id = v.Cluster + "#" + id
			}
			r := live[id]
			if r == nil {
				continue
			}
			delete(live, id)
			if c.Type == "aws_ecs_service" {
				if !slices.Contains(r.Links, inventory.Link{Relation: "cluster", Type: "aws_ecs_cluster", ID: v.Cluster}) {
					return nil, errComputeMetadata
				}
				if v.TaskDefinition == "" {
					continue
				}
				if _, _, ok := ecsDefinitionIdentity(v.TaskDefinition, cfg.Region, account); !ok {
					return nil, errComputeMetadata
				}
				r.Links = append(r.Links, inventory.Link{Relation: "task-definition", Type: "aws_ecs_task_definition", ID: v.TaskDefinition, Inferred: true})
			} else {
				var links []inventory.Link
				for _, role := range []struct{ relation, arn string }{{"task-role", v.TaskRoleArn}, {"execution-role", v.ExecutionRoleArn}} {
					if role.arn == "" {
						continue
					}
					link, err := computePrincipal(role.relation, role.arn, cfg.Region, account)
					if err != nil {
						return nil, err
					}
					link.Inferred = true
					links = append(links, link)
				}
				r.Links = links
			}
		}
		return p.NextToken, nil
	})
}
