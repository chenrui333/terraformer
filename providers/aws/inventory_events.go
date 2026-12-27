// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchevents"
	eventtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchevents/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedulertypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_cloudwatch_event_archive", "events:ListArchives", inventoryEventArchives)
	registerInventory("aws_scheduler_schedule_group", "scheduler:ListScheduleGroups", inventoryScheduleGroups)
	registerInventory("aws_scheduler_schedule", "scheduler:ListSchedules", inventorySchedules)
}

// scheduleTarget returns the service that a schedule invokes, and a link if the
// ARN identifies a type that inventory observes. It never copies the ARN of
// another kind of target.
func scheduleTarget(raw, region string) (string, inventory.Link, bool) {
	var link inventory.Link
	a, err := arn.Parse(raw)
	if err != nil || a.Partition != inventory.AWSPartition(region) || a.Service == "" {
		return "", link, false
	}
	link = inventory.Link{Relation: "target", ID: raw, Account: a.AccountID, Region: a.Region}
	switch a.Service {
	case "sqs":
		link, err = messagingQueueLink(raw, region, "target")
		return a.Service, link, err == nil
	case "sns":
		link.Type = "aws_sns_topic"
	case "lambda":
		link.Type = "aws_lambda_function"
		link.ID, _, _ = lambdaFunctionPath(raw, a.Region, a.AccountID)
	case "logs":
		link.Type, link.ID = "aws_cloudwatch_log_group", computeLogGroup(a)
	case "events":
		bus, ok := strings.CutPrefix(a.Resource, "event-bus/")
		if !ok {
			return a.Service, inventory.Link{}, true // An API destination.
		}
		link.Type, link.ID = "aws_cloudwatch_event_bus", bus
	default:
		return a.Service, inventory.Link{}, true
	}
	if !validDataAccount(a.AccountID) || inventory.AWSPartition(a.Region) != a.Partition || !computeID(link.Type, link.ID) {
		return a.Service, inventory.Link{}, false
	}
	return a.Service, link, true
}

func inventoryEventArchives(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := cloudwatchevents.NewFromConfig(cfg)
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListArchives(ctx, &cloudwatchevents.ListArchivesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Archives == nil {
			return nil, errMessagingMetadata
		}
		for _, v := range p.Archives {
			name := aws.ToString(v.ArchiveName)
			// The list has no archive ARN. Only its bus names an account.
			bus, ok := strings.CutPrefix(computeARN(aws.ToString(v.EventSourceArn), "events", cfg.Region, account), "event-bus/")
			if !ok || !inventoryBusName(bus) || !computeID(c.Type, name) || !seen.first(name) {
				c.Status = inventory.Incomplete
				continue
			}
			config := map[string]string{}
			inventory.SetOptional(config, "state", string(v.State), false)
			// Zero keeps events indefinitely.
			if v.RetentionDays != nil && *v.RetentionDays == 0 {
				v.RetentionDays = nil
			}
			dataInt(config, "retention_days", v.RetentionDays, true)
			r := addObservation(c, account, name, name, account, false, config)
			if v.State != eventtypes.ArchiveStateEnabled {
				r.Ownership, r.Evidence = "unknown", []string{"not-active"}
			}
			computeLinks(r, "event-bus", "aws_cloudwatch_event_bus", bus)
		}
		return p.NextToken, nil
	})
}

func inventoryScheduleGroups(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := scheduler.NewFromConfig(cfg)
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListScheduleGroups(ctx, &scheduler.ListScheduleGroupsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.ScheduleGroups == nil {
			return nil, errMessagingMetadata
		}
		for _, v := range p.ScheduleGroups {
			name := aws.ToString(v.Name)
			if computeARN(aws.ToString(v.Arn), "scheduler", cfg.Region, account) != "schedule-group/"+name || !computeID(c.Type, name) || !seen.first(name) {
				c.Status = inventory.Incomplete
				continue
			}
			config := map[string]string{}
			inventory.SetOptional(config, "state", string(v.State), false)
			r := addObservation(c, account, name, name, account, name == "default", config)
			if r.Ownership == "account" && v.State != schedulertypes.ScheduleGroupStateActive {
				r.Ownership, r.Evidence = "unknown", []string{"not-active"}
			}
		}
		return p.NextToken, nil
	})
}

// GetSchedule returns the target input. The list names only the target.
func inventorySchedules(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := scheduler.NewFromConfig(cfg)
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListSchedules(ctx, &scheduler.ListSchedulesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Schedules == nil {
			return nil, errMessagingMetadata
		}
		for _, v := range p.Schedules {
			group, name := aws.ToString(v.GroupName), aws.ToString(v.Name)
			id := schedulerScheduleImportID(group, name)
			if computeARN(aws.ToString(v.Arn), "scheduler", cfg.Region, account) != "schedule/"+group+"/"+name || !computeID(c.Type, id) || !seen.first(id) {
				c.Status = inventory.Incomplete
				continue
			}
			config := map[string]string{}
			inventory.SetOptional(config, "state", string(v.State), false)
			r := addObservation(c, account, id, name, account, false, config)
			computeLinks(r, "group", "aws_scheduler_schedule_group", group)
			if v.Target == nil {
				c.Status = inventory.Incomplete
				continue
			}
			target := aws.ToString(v.Target.Arn)
			// A universal target names an API operation, not a resource.
			if operation, ok := strings.CutPrefix(universalTarget(target), "aws-sdk:"); ok {
				service, _, _ := strings.Cut(operation, ":")
				config["target_service"] = "aws-sdk:" + service
				continue
			}
			service, link, ok := scheduleTarget(target, cfg.Region)
			if !ok {
				c.Status = inventory.Incomplete
			}
			inventory.SetOptional(config, "target_service", service, false)
			if link.ID != "" {
				r.Links = append(r.Links, link)
			}
		}
		return p.NextToken, nil
	})
}

// universalTarget returns the resource part of an ARN such as
// arn:aws:scheduler:::aws-sdk:sqs:sendMessage.
func universalTarget(raw string) string {
	a, err := arn.Parse(raw)
	if err != nil || a.Service != "scheduler" || a.AccountID != "" {
		return ""
	}
	return a.Resource
}
