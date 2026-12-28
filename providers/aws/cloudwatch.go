// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchevents"
	eventtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchevents/types"
	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var cloudwatchAllowEmptyValues = []string{"tags."}

const defaultEventBusName = "default"

type CloudWatchGenerator struct {
	AWSService
}

func (g *CloudWatchGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}

	cloudwatchSvc := cloudwatch.NewFromConfig(config)
	if err := g.loadAlarms(cloudwatchSvc); err != nil {
		return err
	}
	if err := g.loadDashboards(cloudwatchSvc); err != nil {
		return err
	}
	return g.createEventResources(cloudwatchevents.NewFromConfig(config))
}

func (g *CloudWatchGenerator) createEventResources(eventsSvc *cloudwatchevents.Client) error {
	if g.wantsCloudWatch("cloudwatch_event_bus", "cloudwatch_event_bus_policy", "cloudwatch_event_rule", "cloudwatch_event_target") {
		eventBusNames, err := g.createEventBuses(eventsSvc)
		if err != nil {
			return err
		}
		if err := g.createRules(eventsSvc, eventBusNames); err != nil {
			return err
		}
	}
	if g.wantsCloudWatch("cloudwatch_event_archive") {
		if err := g.createArchives(eventsSvc); err != nil {
			return err
		}
	}
	if g.wantsCloudWatch("cloudwatch_event_api_destination") {
		return g.createAPIDestinations(eventsSvc)
	}
	return nil
}

func (g *CloudWatchGenerator) PostConvertHook() error {
	if err := g.convertAlarmResources(); err != nil {
		return err
	}
	return g.convertEventResources()
}

// Event patterns, target inputs and policies are opaque bodies that can
// contain template markers.
func (g *CloudWatchGenerator) convertEventResources() error {
	for i, resource := range g.Resources {
		if strings.HasPrefix(resource.InstanceInfo.Type, "aws_cloudwatch_event_") {
			terraformutils.EscapeResourceLiterals(g.Resources[i : i+1])
			for _, batch := range nestedBlocks(resource.Item, "batch_target") {
				deleteZeroArguments(batch, "array_size", "job_attempts")
			}
		}
	}
	return nil
}

func (g *CloudWatchGenerator) createEventBuses(eventsSvc *cloudwatchevents.Client) ([]string, error) {
	wantsBuses := g.wantsCloudWatch("cloudwatch_event_bus")
	wantsPolicies := g.wantsCloudWatch("cloudwatch_event_bus_policy")
	var eventBusNames []string
	var nextToken *string
	seen := awsPageTokens{}
	for {
		output, err := eventsSvc.ListEventBuses(context.TODO(), &cloudwatchevents.ListEventBusesInput{
			NextToken: nextToken,
		})
		if err != nil {
			return nil, err
		}
		if err := seen.check("ListEventBuses", output.NextToken, false); err != nil {
			return nil, err
		}
		for _, eventBus := range output.EventBuses {
			eventBusName := StringValue(eventBus.Name)
			if eventBusName == "" {
				continue
			}
			eventBusNames = append(eventBusNames, eventBusName)
			if wantsBuses && eventBusName != defaultEventBusName {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					eventBusName,
					eventBusName,
					"aws_cloudwatch_event_bus",
					"aws",
					cloudwatchAllowEmptyValues))
			}
			if wantsPolicies && StringValue(eventBus.Policy) != "" {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					eventBusName,
					cloudwatchEventResourceName(eventBusName, "policy"),
					"aws_cloudwatch_event_bus_policy",
					"aws",
					cloudwatchAllowEmptyValues))
			}
		}
		nextToken = output.NextToken
		if !awsHasMorePages(nextToken) {
			break
		}
	}
	if len(eventBusNames) == 0 {
		eventBusNames = append(eventBusNames, defaultEventBusName)
	}
	return eventBusNames, nil
}

func (g *CloudWatchGenerator) createRules(eventsSvc *cloudwatchevents.Client, eventBusNames []string) error {
	for _, eventBusName := range eventBusNames {
		// IDs of rules and targets on the default bus omit its name.
		onBus := func(separators int) func(string) bool {
			return func(id string) bool {
				if eventBusName == defaultEventBusName {
					return strings.Count(id, "/") == separators
				}
				return strings.HasPrefix(id, eventBusName+"/")
			}
		}
		if !g.selectsEvent("cloudwatch_event_rule", onBus(0)) && !g.selectsEvent("cloudwatch_event_target", onBus(1)) {
			continue
		}
		resources, err := g.rulesForEventBus(eventsSvc, eventBusName)
		if err != nil {
			if eventNotFound(err) {
				continue // The bus was deleted since it was listed.
			}
			return fmt.Errorf("EventBridge rules for event bus %q: %w", eventBusName, err)
		}
		g.Resources = append(g.Resources, resources...)
	}
	return nil
}

// selectsEvent reports whether a type is wanted and every ID filter that
// applies to it accepts an ID that matches.
func (g *CloudWatchGenerator) selectsEvent(kind string, matches func(id string) bool) bool {
	return g.wantsCloudWatch(kind) && !slices.ContainsFunc(g.Filter, func(filter terraformutils.ResourceFilter) bool {
		return filter.FieldPath == "id" && filter.IsApplicable(kind) && !slices.ContainsFunc(filter.AcceptableValues, matches)
	})
}

func eventNotFound(err error) bool {
	var notFound *eventtypes.ResourceNotFoundException
	return errors.As(err, &notFound)
}

func (g *CloudWatchGenerator) rulesForEventBus(eventsSvc *cloudwatchevents.Client, eventBusName string) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	var nextToken *string
	seen := awsPageTokens{}
	for {
		output, err := eventsSvc.ListRules(context.TODO(), &cloudwatchevents.ListRulesInput{
			EventBusName: aws.String(eventBusName),
			NextToken:    nextToken,
		})
		if err != nil {
			return nil, err
		}
		if err := seen.check("ListRules", output.NextToken, false); err != nil {
			return nil, err
		}
		for _, rule := range output.Rules {
			resource, ok := newCloudwatchEventRuleResource(eventBusName, rule)
			ruleID := cloudwatchEventRuleImportID(eventBusName, StringValue(rule.Name))
			if !ok {
				continue
			}
			if g.selectsEvent("cloudwatch_event_target", func(id string) bool { return strings.HasPrefix(id, ruleID+"/") }) {
				targets, err := g.targetsForRule(eventsSvc, eventBusName, StringValue(rule.Name))
				if err != nil {
					if eventNotFound(err) {
						continue // The rule was deleted since it was listed.
					}
					return nil, fmt.Errorf("targets of rule %q: %w", ruleID, err)
				}
				resources = append(resources, targets...)
			}
			if g.selectsEvent("cloudwatch_event_rule", func(id string) bool { return id == ruleID }) {
				resources = append(resources, resource)
			}
		}
		nextToken = output.NextToken
		if !awsHasMorePages(nextToken) {
			return resources, nil
		}
	}
}

func newCloudwatchEventRuleResource(eventBusName string, rule eventtypes.Rule) (terraformutils.Resource, bool) {
	ruleName := StringValue(rule.Name)
	// AWS services own managed rules and their targets, for example the rule
	// that feeds an archive. Changing them needs a forced API call.
	if ruleName == "" || StringValue(rule.ManagedBy) != "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewSimpleResource(
		cloudwatchEventRuleImportID(eventBusName, ruleName),
		cloudwatchEventResourceName(eventBusName, ruleName),
		"aws_cloudwatch_event_rule",
		"aws",
		cloudwatchAllowEmptyValues)
	// Provider read also populates the deprecated or derived argument that
	// conflicts with each of state and name.
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^is_enabled$", "^name_prefix$")
	return resource, true
}

func (g *CloudWatchGenerator) targetsForRule(eventsSvc *cloudwatchevents.Client, eventBusName, ruleName string) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	var nextToken *string
	seen := awsPageTokens{}
	for {
		output, err := eventsSvc.ListTargetsByRule(context.TODO(), &cloudwatchevents.ListTargetsByRuleInput{
			EventBusName: aws.String(eventBusName),
			Rule:         aws.String(ruleName),
			NextToken:    nextToken,
		})
		if err != nil {
			return nil, err
		}
		if err := seen.check("ListTargetsByRule", output.NextToken, false); err != nil {
			return nil, err
		}
		for _, target := range output.Targets {
			targetID := StringValue(target.Id)
			if targetID == "" {
				continue
			}
			importID := cloudwatchEventTargetImportID(eventBusName, ruleName, targetID)
			if cloudwatchEventTargetMayContainSecret(target) {
				log.Printf("skipping EventBridge target %s: HTTP parameters may contain a credential", importID)
				g.CountSkipped(importreport.ReasonCredential, "aws_cloudwatch_event_target", importID)
				continue
			}
			resources = append(resources, terraformutils.NewResource(
				importID,
				cloudwatchEventResourceName(eventBusName, ruleName, targetID),
				"aws_cloudwatch_event_target",
				"aws",
				map[string]string{
					"event_bus_name": eventBusName,
					"rule":           ruleName,
					"target_id":      targetID,
				},
				cloudwatchAllowEmptyValues,
				map[string]interface{}{}))
		}
		nextToken = output.NextToken
		if !awsHasMorePages(nextToken) {
			return resources, nil
		}
	}
}

func cloudwatchEventTargetMayContainSecret(target eventtypes.Target) bool {
	if target.HttpParameters == nil {
		return false
	}
	for _, parameters := range []map[string]string{target.HttpParameters.HeaderParameters, target.HttpParameters.QueryStringParameters} {
		for name := range parameters {
			if credentials.Parameter(name) {
				return true
			}
		}
	}
	return slices.ContainsFunc(target.HttpParameters.PathParameterValues, credentials.PathSegment)
}

func (g *CloudWatchGenerator) createArchives(eventsSvc *cloudwatchevents.Client) error {
	var nextToken *string
	seen := awsPageTokens{}
	for {
		output, err := eventsSvc.ListArchives(context.TODO(), &cloudwatchevents.ListArchivesInput{
			NextToken: nextToken,
		})
		if err != nil {
			return err
		}
		if err := seen.check("ListArchives", output.NextToken, false); err != nil {
			return err
		}
		for _, archive := range output.Archives {
			archiveName := StringValue(archive.ArchiveName)
			g.countUnready(archive.State != eventtypes.ArchiveStateCreating && archive.State != eventtypes.ArchiveStateCreateFailed, "aws_cloudwatch_event_archive", archiveName, importreport.ReasonNotReady)
			if archiveName == "" || archive.State == eventtypes.ArchiveStateCreating || archive.State == eventtypes.ArchiveStateCreateFailed {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				archiveName,
				archiveName,
				"aws_cloudwatch_event_archive",
				"aws",
				cloudwatchAllowEmptyValues))
		}
		nextToken = output.NextToken
		if !awsHasMorePages(nextToken) {
			break
		}
	}
	return nil
}

func (g *CloudWatchGenerator) createAPIDestinations(eventsSvc *cloudwatchevents.Client) error {
	var nextToken *string
	seen := awsPageTokens{}
	for {
		output, err := eventsSvc.ListApiDestinations(context.TODO(), &cloudwatchevents.ListApiDestinationsInput{
			NextToken: nextToken,
		})
		if err != nil {
			return err
		}
		if err := seen.check("ListApiDestinations", output.NextToken, false); err != nil {
			return err
		}
		for _, destination := range output.ApiDestinations {
			destinationName := StringValue(destination.Name)
			if destinationName == "" {
				continue
			}
			if credentials.URL(StringValue(destination.InvocationEndpoint)) {
				log.Printf("skipping EventBridge API destination %s: endpoint may contain a credential", destinationName)
				g.CountSkipped(importreport.ReasonCredential, "aws_cloudwatch_event_api_destination", destinationName)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				destinationName,
				destinationName,
				"aws_cloudwatch_event_api_destination",
				"aws",
				cloudwatchAllowEmptyValues))
		}
		nextToken = output.NextToken
		if !awsHasMorePages(nextToken) {
			break
		}
	}
	return nil
}

func cloudwatchEventRuleImportID(eventBusName, ruleName string) string {
	if eventBusName == "" || eventBusName == defaultEventBusName {
		return ruleName
	}
	return eventBusName + "/" + ruleName
}

func cloudwatchEventTargetImportID(eventBusName, ruleName, targetID string) string {
	if eventBusName == "" || eventBusName == defaultEventBusName {
		return ruleName + "/" + targetID
	}
	return eventBusName + "/" + ruleName + "/" + targetID
}

func cloudwatchEventResourceName(parts ...string) string {
	var name string
	for i, part := range parts {
		if part == "" || (i == 0 && part == defaultEventBusName) {
			continue
		}
		if name != "" {
			name += "_"
		}
		name += part
	}
	return name
}
