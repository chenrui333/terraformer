//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchevents"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

func init() {
	registerInventory("aws_cloudwatch_event_bus", "events:ListEventBuses", inventoryEventBuses)
	registerInventory("aws_cloudwatch_event_rule", "events:ListEventBuses", inventoryEventBuses)
}

var inventoryEventName = lazyregexp.New(`^[A-Za-z0-9_.-]{1,64}$`)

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
				// The listing carries the resource policy. Keep only its presence.
				addObservation(c, account, name, name, account, name == defaultEventBusName, map[string]string{"policy_attached": strconv.FormatBool(aws.ToString(bus.Policy) != "")})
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
			// A rule needs a schedule, a pattern or both. Patterns stay out.
			schedule := aws.ToString(rule.ScheduleExpression)
			config := map[string]string{"state": string(rule.State)}
			inventory.SetOptional(config, "schedule_expression", schedule, aws.ToString(rule.EventPattern) != "")
			r := addObservation(c, account, id, name, account, aws.ToString(rule.ManagedBy) != "", config)
			computeLinks(r, "event-bus", "aws_cloudwatch_event_bus", bus)
		}
		return p.NextToken, nil
	})
}
