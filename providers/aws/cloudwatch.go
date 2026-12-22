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
	"github.com/chenrui333/terraformer/terraformutils"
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
	if !g.wantsCloudWatch("cloudwatch_event_api_destination", "cloudwatch_event_archive", "cloudwatch_event_bus",
		"cloudwatch_event_bus_policy", "cloudwatch_event_rule", "cloudwatch_event_target") {
		return nil
	}

	return g.createEventResources(cloudwatchevents.NewFromConfig(config))
}

func (g *CloudWatchGenerator) createEventResources(eventsSvc *cloudwatchevents.Client) error {
	eventBusNames, err := g.createEventBuses(eventsSvc)
	if err != nil {
		return err
	}
	if err := g.createRules(eventsSvc, eventBusNames); err != nil {
		return err
	}
	if err := g.createArchives(eventsSvc); err != nil {
		return err
	}
	return g.createAPIDestinations(eventsSvc)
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
			if eventBusName != defaultEventBusName {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					eventBusName,
					eventBusName,
					"aws_cloudwatch_event_bus",
					"aws",
					cloudwatchAllowEmptyValues))
			}
			if StringValue(eventBus.Policy) != "" {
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
		load, self := g.selectEventBus(eventBusName)
		if !load {
			continue
		}
		resources, err := g.rulesForEventBus(eventsSvc, eventBusName)
		if err != nil {
			if eventNotFound(err) {
				continue // The bus was deleted since it was listed.
			}
			return fmt.Errorf("EventBridge rules for event bus %q: %w", eventBusName, err)
		}
		if !self {
			resources = keepAWSFilteredTypes(g.Filter, resources)
		}
		g.Resources = append(g.Resources, resources...)
	}
	return nil
}

// selectEventBus is selectAWSParent for IDs that omit the default bus. Rule and
// target filters can therefore reach a bus that a bus filter leaves out.
func (g *CloudWatchGenerator) selectEventBus(name string) (load, self bool) {
	if awsIDFilterAllows(awsTypedIDFilterValues(g.Filter, "cloudwatch_event_bus"), name) {
		return true, true
	}
	return slices.ContainsFunc(g.Filter, func(filter terraformutils.ResourceFilter) bool {
		depth := 0 // Separators in the ID of a child on the default bus.
		switch filter.ServiceName {
		case "cloudwatch_event_rule":
		case "cloudwatch_event_target":
			depth = 1
		default:
			return false
		}
		return filter.FieldPath != "id" || slices.ContainsFunc(filter.AcceptableValues, func(id string) bool {
			if name == defaultEventBusName {
				return strings.Count(id, "/") == depth
			}
			return strings.HasPrefix(id, name+"/")
		})
	}), false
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
			load, self := selectAWSParent(g.Filter, "cloudwatch_event_rule", "cloudwatch_event_target", ruleID, "/")
			if !load {
				continue
			}
			var targets []terraformutils.Resource
			if g.wantsTargetsOf(ruleID) {
				if targets, err = targetsForRule(eventsSvc, eventBusName, StringValue(rule.Name)); err != nil {
					if eventNotFound(err) {
						continue // The rule was deleted since it was listed.
					}
					return nil, fmt.Errorf("targets of rule %q: %w", ruleID, err)
				}
			}
			if self {
				resources = append(resources, resource)
			} else {
				targets = keepAWSFilteredTypes(g.Filter, targets)
			}
			resources = append(resources, targets...)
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

// wantsTargetsOf avoids a request per rule when target ID filters name others.
func (g *CloudWatchGenerator) wantsTargetsOf(ruleID string) bool {
	targetIDs := awsTypedIDFilterValues(g.Filter, "cloudwatch_event_target")
	if len(targetIDs) == 0 {
		return true
	}
	for id := range targetIDs {
		if strings.HasPrefix(id, ruleID+"/") {
			return true
		}
	}
	return false
}

func targetsForRule(eventsSvc *cloudwatchevents.Client, eventBusName, ruleName string) ([]terraformutils.Resource, error) {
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
			if httpParameterMayBeSecret(name) {
				return true
			}
		}
	}
	return slices.ContainsFunc(target.HttpParameters.PathParameterValues, opaquePathSegment)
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
			if endpointMayContainSecret(StringValue(destination.InvocationEndpoint)) {
				log.Printf("skipping EventBridge API destination %s: endpoint may contain a credential", destinationName)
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
