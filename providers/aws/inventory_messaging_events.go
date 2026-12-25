//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchevents"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/chenrui333/terraformer/internal/inventory"
	strict "sigs.k8s.io/json"
)

func init() {
	registerInventory("aws_cloudwatch_event_bus", "events:ListEventBuses", inventoryEventBuses)
	registerInventory("aws_cloudwatch_event_rule", "events:ListEventBuses", inventoryEventBuses)
	registerInventory("aws_cloudwatch_event_target", "config:SelectResourceConfig", inventoryMessagingProjection)
}

var inventoryEventName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func inventoryBusName(name string) bool {
	return len(name) <= 256 && computeID("aws_cloudwatch_event_bus", name)
}

func inventoryEventBuses(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := cloudwatchevents.NewFromConfig(cfg)
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListEventBuses(ctx, &cloudwatchevents.ListEventBusesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.EventBuses == nil {
			return nil, errMessagingMetadata
		}
		for _, bus := range p.EventBuses {
			name := aws.ToString(bus.Name)
			if !inventoryBusName(name) || !seen.first(name) || computeARN(aws.ToString(bus.Arn), "events", cfg.Region, account) != "event-bus/"+name {
				return nil, errMessagingMetadata
			}
			if c.Type == "aws_cloudwatch_event_bus" {
				addObservation(c, account, name, name, account, name == defaultEventBusName, nil)
			} else if err := inventoryEventRules(ctx, client, c, account, cfg.Region, name); err != nil {
				c.Status = inventory.Incomplete
				return nil, err
			}
		}
		return p.NextToken, nil
	})
}

func inventoryEventRules(ctx context.Context, client *cloudwatchevents.Client, c *inventory.Collection, account, region, bus string) error {
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListRules(ctx, &cloudwatchevents.ListRulesInput{EventBusName: &bus, NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Rules == nil {
			return nil, errMessagingMetadata
		}
		for _, rule := range p.Rules {
			name := aws.ToString(rule.Name)
			id := cloudwatchEventRuleImportID(bus, name)
			if !inventoryEventName.MatchString(name) || !seen.first(id) || rule.EventBusName != nil && *rule.EventBusName != bus || computeARN(aws.ToString(rule.Arn), "events", region, account) != "rule/"+id {
				return nil, errMessagingMetadata
			}
			switch rule.State {
			case "ENABLED", "DISABLED", "ENABLED_WITH_ALL_CLOUDTRAIL_MANAGEMENT_EVENTS":
			default:
				return nil, errMessagingMetadata
			}
			r := addObservation(c, account, id, name, account, aws.ToString(rule.ManagedBy) != "", map[string]string{"state": string(rule.State)})
			computeLinks(r, "event-bus", "aws_cloudwatch_event_bus", bus)
		}
		return p.NextToken, nil
	})
}

// ListTargetsByRule includes input payloads and HTTP parameters; native MSK
// cluster reads can return ZooKeeper connection strings. Query only specific
// Config fields. Recording can be stale or disabled even for an empty page.
func inventoryMessagingProjection(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var query string
	switch c.Type {
	case "aws_cloudwatch_event_target":
		query = `SELECT arn, configuration.EventBusName, configuration.Name, configuration.Targets.Id, configuration.Targets.Arn, configuration.Targets.DeadLetterConfig.Arn WHERE resourceType = 'AWS::Events::Rule'`
	case "aws_msk_cluster":
		query = `SELECT arn, configuration.ClusterName, configuration.NumberOfBrokerNodes, configuration.ConfigurationInfo.Arn, configuration.ConfigurationInfo.Revision, configuration.BrokerNodeGroupInfo.ClientSubnets, configuration.BrokerNodeGroupInfo.SecurityGroups, relationships.resourceType, relationships.resourceId WHERE resourceType = 'AWS::MSK::Cluster'`
	case "aws_msk_serverless_cluster":
		query = `SELECT arn, configuration.ClusterName, configuration.VpcConfigs.SubnetIds, configuration.VpcConfigs.SecurityGroups WHERE resourceType = 'AWS::MSK::ServerlessCluster'`
	}
	client := (*configserviceSDKReader)(configservice.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.SelectResourceConfig(ctx, &configservice.SelectResourceConfigInput{Expression: &query, NextToken: token})
		if err != nil {
			return nil, err
		}
		c.Status = inventory.Incomplete
		if p.Results == nil {
			return nil, errMessagingMetadata
		}
		for _, row := range p.Results {
			if c.Type == "aws_cloudwatch_event_target" {
				err = inventoryEventTargets(c, account, cfg.Region, row, seen)
			} else {
				err = inventoryMSKCluster(c, account, cfg.Region, row, seen)
			}
			if err != nil {
				return nil, err
			}
		}
		return p.NextToken, nil
	})
}

func inventoryEventTargets(c *inventory.Collection, account, region, row string, seen computeSeen) error {
	var data struct {
		ARN           string `json:"arn"`
		Configuration struct {
			EventBusName, Name string
			Targets            []struct {
				ID               string `json:"Id"`
				ARN              string `json:"Arn"`
				DeadLetterConfig *struct{ Arn string }
			}
		} `json:"configuration"`
	}
	if problems, err := strict.UnmarshalStrict([]byte(row), &data, strict.DisallowDuplicateFields); err != nil || len(problems) > 0 {
		return errMessagingMetadata
	}
	v := data.Configuration
	if v.EventBusName == "" {
		v.EventBusName = defaultEventBusName
	}
	rule := cloudwatchEventRuleImportID(v.EventBusName, v.Name)
	if !inventoryBusName(v.EventBusName) || !inventoryEventName.MatchString(v.Name) || computeARN(data.ARN, "events", region, account) != "rule/"+rule || !seen.first(rule) {
		return errMessagingMetadata
	}
	targets := computeSeen{}
	for _, target := range v.Targets {
		if !inventoryEventName.MatchString(target.ID) || !targets.first(target.ID) {
			return errMessagingMetadata
		}
		id := cloudwatchEventTargetImportID(v.EventBusName, v.Name, target.ID)
		r := inventory.Resource{ID: id, Name: target.ID, Ownership: "unknown", Evidence: []string{"config-recording"}}
		computeLinks(&r, "rule", "aws_cloudwatch_event_rule", rule)
		if err := inventoryEventDestination(&r, target.ARN, region); err != nil {
			return err
		}
		if dlq := target.DeadLetterConfig; dlq != nil {
			link, err := messagingQueueLink(dlq.Arn, region, "dead-letter-queue")
			if err != nil || link.Region != region {
				return errMessagingMetadata
			}
			r.Links = append(r.Links, link)
		}
		c.Resources = append(c.Resources, r)
	}
	return nil
}

func inventoryEventDestination(r *inventory.Resource, raw, region string) error {
	a, err := arn.Parse(raw)
	if err != nil || a.Partition != inventory.AWSPartition(region) {
		return errMessagingMetadata
	}
	link := inventory.Link{Relation: "destination", Account: a.AccountID, Region: a.Region}
	switch a.Service {
	case "sqs":
		link, err = messagingQueueLink(raw, region, link.Relation)
		if err != nil {
			return err
		}
	case "sns":
		if !computeID("aws_sns_topic", raw) {
			return errMessagingMetadata
		}
		link.Type, link.ID = "aws_sns_topic", raw
	case "events":
		bus, ok := strings.CutPrefix(a.Resource, "event-bus/")
		if !ok {
			return nil // Never expose API destinations.
		}
		if !inventoryBusName(bus) {
			return errMessagingMetadata
		}
		link.Type, link.ID = "aws_cloudwatch_event_bus", bus
	case "lambda":
		name, ok := strings.CutPrefix(a.Resource, "function:")
		if !ok || !computeID("aws_lambda_function", name) {
			return nil // Aliases and versions are not the unqualified function.
		}
		link.Type, link.ID = "aws_lambda_function", name
	default:
		return nil
	}
	if !accountNumber.MatchString(link.Account) || inventory.AWSPartition(link.Region) != a.Partition {
		return errMessagingMetadata
	}
	r.Links = append(r.Links, link)
	return nil
}
