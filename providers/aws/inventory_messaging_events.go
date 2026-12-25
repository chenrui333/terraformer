//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"regexp"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchevents"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_cloudwatch_event_bus", "events:ListEventBuses", inventoryEventBuses)
	registerInventory("aws_cloudwatch_event_rule", "events:ListEventBuses", inventoryEventBuses)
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
