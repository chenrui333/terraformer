// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/iancoleman/strcase"
)

// An empty pattern matches every event and is a required argument.
var logsAllowEmptyValues = []string{"tags.", "^filter_pattern$", "^pattern$"}

// CloudWatch creates this account policy for vended logs and extends it whenever
// another log group receives them.
const logsVendedDeliveryPolicy = "AWSLogDeliveryWrite20150319"

const (
	logsAnomalyDetectorResourceType           = "aws_cloudwatch_log_anomaly_detector"
	logsDeliveryResourceType                  = "aws_cloudwatch_log_delivery"
	logsDeliveryDestinationResourceType       = "aws_cloudwatch_log_delivery_destination"
	logsDeliveryDestinationPolicyResourceType = "aws_cloudwatch_log_delivery_destination_policy"
	logsDeliverySourceResourceType            = "aws_cloudwatch_log_delivery_source"
	logsDestinationPolicyResourceType         = "aws_cloudwatch_log_destination_policy"
	logsIndexPolicyResourceType               = "aws_cloudwatch_log_index_policy"
	logsTransformerResourceType               = "aws_cloudwatch_log_transformer"
)

var logsAccountPolicyTypes = []types.PolicyType{
	types.PolicyTypeDataProtectionPolicy,
	types.PolicyTypeSubscriptionFilterPolicy,
	types.PolicyTypeFieldIndexPolicy,
	types.PolicyTypeTransformerPolicy,
}

type logsResourceLoader struct {
	name  string
	kinds []string
	load  func() error
}

type LogsGenerator struct {
	AWSService
}

func (g *LogsGenerator) createResources(logGroups *cloudwatchlogs.DescribeLogGroupsOutput) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, logGroup := range logGroups.LogGroups {
		resourceName := StringValue(logGroup.LogGroupName)

		attributes := map[string]string{}

		if logGroup.RetentionInDays != nil {
			attributes["retention_in_days"] = strconv.FormatInt(int64(*logGroup.RetentionInDays), 10)
		}

		if logGroup.KmsKeyId != nil {
			attributes["kms_key_id"] = *logGroup.KmsKeyId
		}

		resource := terraformutils.NewResource(
			resourceName,
			resourceName,
			"aws_cloudwatch_log_group",
			"aws",
			attributes,
			logsAllowEmptyValues,
			map[string]interface{}{})
		// The provider derives a prefix from generated names, but it conflicts with name.
		resource.IgnoreKeys = append(resource.IgnoreKeys, "^name_prefix$")
		resources = append(resources, resource)
	}
	return resources
}

// Generate TerraformResources from AWS API
func (g *LogsGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	return g.loadLogs((*cloudwatchlogsSDKReader)(cloudwatchlogs.NewFromConfig(config)))
}

func (g *LogsGenerator) wantsLogs(kinds ...string) bool {
	return selectsAWSResource(g.Filter, []string{"cloudwatch_log_", "cloudwatch_query_definition"}, kinds...)
}

func (g *LogsGenerator) loadLogs(svc *cloudwatchlogsSDKReader) error {
	var logGroups, standard []types.LogGroup
	perGroup := []string{
		"cloudwatch_log_group", "cloudwatch_log_subscription_filter", "cloudwatch_log_data_protection_policy",
		"cloudwatch_log_index_policy", "cloudwatch_log_transformer", "cloudwatch_log_resource_policy",
	}
	if g.wantsLogs(perGroup...) {
		seen := awsPageTokens{}
		p := cloudwatchlogs.NewDescribeLogGroupsPaginator(svc, &cloudwatchlogs.DescribeLogGroupsInput{})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				return fmt.Errorf("describe CloudWatch log groups: %w", err)
			}
			if err := seen.check("DescribeLogGroups", page.NextToken, false); err != nil {
				return err
			}
			if g.wantsLogs("cloudwatch_log_group") {
				g.Resources = append(g.Resources, g.createResources(page)...)
			}
			for _, logGroup := range page.LogGroups {
				if StringValue(logGroup.LogGroupName) == "" {
					continue
				}
				logGroups = append(logGroups, logGroup)
				// Only the Standard class supports subscriptions, data
				// protection, field indexes and transformers.
				if logGroup.LogGroupClass == "" || logGroup.LogGroupClass == types.LogGroupClassStandard {
					standard = append(standard, logGroup)
				}
			}
		}
	}
	standardNames := make([]string, len(standard))
	for i, logGroup := range standard {
		standardNames[i] = StringValue(logGroup.LogGroupName)
	}
	return g.loadLogResources(
		logsResourceLoader{"metric filters", []string{"cloudwatch_log_metric_filter"}, func() error { return g.addMetricFilters(svc) }},
		logsResourceLoader{"subscription filters", []string{"cloudwatch_log_subscription_filter"}, func() error { return g.addSubscriptionFilters(svc, standardNames) }},
		logsResourceLoader{"data protection policies", []string{"cloudwatch_log_data_protection_policy"}, func() error { return g.addDataProtectionPolicies(svc, standardNames) }},
		logsResourceLoader{"destinations", []string{"cloudwatch_log_destination", "cloudwatch_log_destination_policy"}, func() error { return g.addDestinations(svc) }},
		logsResourceLoader{"index policies", []string{"cloudwatch_log_index_policy"}, func() error { return g.addIndexPolicies(svc, standardNames) }},
		logsResourceLoader{"delivery sources", []string{"cloudwatch_log_delivery_source"}, func() error { return g.addDeliverySources(svc) }},
		logsResourceLoader{"delivery destinations", []string{"cloudwatch_log_delivery_destination", "cloudwatch_log_delivery_destination_policy"}, func() error { return g.addDeliveryDestinations(svc) }},
		logsResourceLoader{"deliveries", []string{"cloudwatch_log_delivery"}, func() error { return g.addDeliveries(svc) }},
		logsResourceLoader{"anomaly detectors", []string{"cloudwatch_log_anomaly_detector"}, func() error { return g.addAnomalyDetectors(svc) }},
		logsResourceLoader{"transformers", []string{"cloudwatch_log_transformer"}, func() error { return g.addTransformers(svc, standard) }},
		logsResourceLoader{"resource policies", []string{"cloudwatch_log_resource_policy"}, func() error { return g.addResourcePolicies(svc, logGroups) }},
		logsResourceLoader{"account policies", []string{"cloudwatch_log_account_policy"}, func() error { return g.addAccountPolicies(svc) }},
		logsResourceLoader{"query definitions", []string{"cloudwatch_query_definition"}, func() error { return g.addQueryDefinitions(svc) }},
	)
}

func (g *LogsGenerator) loadLogResources(loaders ...logsResourceLoader) error {
	for _, loader := range loaders {
		if !g.wantsLogs(loader.kinds...) {
			continue
		}
		if err := loader.load(); err != nil {
			var apiErr smithy.APIError
			// The regional service itself reports that it lacks this API.
			if errors.As(err, &apiErr) && apiErr.ErrorCode() == "UnknownOperationException" {
				log.Printf("skipping CloudWatch Logs %s: not available in this region", loader.name)
				g.countUnread(importreport.ReasonUnavailable, loader.kinds...)
				continue
			}
			return fmt.Errorf("discover CloudWatch Logs %s: %w", loader.name, err)
		}
	}
	return nil
}

func (g *LogsGenerator) addMetricFilters(svc *cloudwatchlogsSDKReader) error {
	seen := awsPageTokens{}
	p := cloudwatchlogs.NewDescribeMetricFiltersPaginator(svc, &cloudwatchlogs.DescribeMetricFiltersInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeMetricFilters", page.NextToken, false); err != nil {
			return err
		}
		for _, filter := range page.MetricFilters {
			filterName, logGroupName := StringValue(filter.FilterName), StringValue(filter.LogGroupName)
			if filterName == "" || logGroupName == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				filterName,
				logsResourceName(logGroupName, filterName),
				"aws_cloudwatch_log_metric_filter",
				"aws",
				map[string]string{
					"log_group_name": logGroupName,
					"name":           filterName,
				},
				logsAllowEmptyValues,
				map[string]interface{}{}))
		}
	}
	return nil
}

func (g *LogsGenerator) addSubscriptionFilters(svc *cloudwatchlogsSDKReader, logGroupNames []string) error {
	for _, logGroupName := range logGroupNames {
		seen := awsPageTokens{}
		p := cloudwatchlogs.NewDescribeSubscriptionFiltersPaginator(svc, &cloudwatchlogs.DescribeSubscriptionFiltersInput{
			LogGroupName: &logGroupName,
		})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if logsResourceNotFound(err) {
				break // The group disappeared after it was listed.
			}
			if err != nil {
				return err
			}
			if err := seen.check("DescribeSubscriptionFilters", page.NextToken, false); err != nil {
				return err
			}
			for _, filter := range page.SubscriptionFilters {
				filterName := StringValue(filter.FilterName)
				if filterName == "" {
					continue
				}
				g.Resources = append(g.Resources, terraformutils.NewResource(
					fmt.Sprintf("%s|%s", logGroupName, filterName),
					logsResourceName(logGroupName, filterName),
					"aws_cloudwatch_log_subscription_filter",
					"aws",
					map[string]string{
						"log_group_name": logGroupName,
						"name":           filterName,
					},
					logsAllowEmptyValues,
					map[string]interface{}{}))
			}
		}
	}
	return nil
}

// AWS does not provide a list API for log group data protection policies, so
// this loader probes each log group that supports one.
func (g *LogsGenerator) addDataProtectionPolicies(svc *cloudwatchlogsSDKReader, logGroupNames []string) error {
	for _, logGroupName := range logGroupNames {
		output, err := svc.GetDataProtectionPolicy(context.TODO(), &cloudwatchlogs.GetDataProtectionPolicyInput{
			LogGroupIdentifier: &logGroupName,
		})
		if err != nil {
			if logsResourceNotFound(err) {
				continue
			}
			return err
		}
		if StringValue(output.PolicyDocument) == "" {
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			logGroupName,
			logGroupName,
			"aws_cloudwatch_log_data_protection_policy",
			"aws",
			map[string]string{
				"log_group_name": logGroupName,
			},
			logsAllowEmptyValues,
			map[string]interface{}{}))
	}
	return nil
}

func (g *LogsGenerator) addDestinations(svc *cloudwatchlogsSDKReader) error {
	p := cloudwatchlogs.NewDescribeDestinationsPaginator(svc, &cloudwatchlogs.DescribeDestinationsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, destination := range page.Destinations {
			destinationName := StringValue(destination.DestinationName)
			if destinationName == "" {
				continue
			}
			if g.wantsLogs("cloudwatch_log_destination") {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					destinationName,
					destinationName,
					"aws_cloudwatch_log_destination",
					"aws",
					logsAllowEmptyValues))
			}
			if resource, ok := newLogsDestinationPolicyResource(destination); ok && g.wantsLogs("cloudwatch_log_destination_policy") {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *LogsGenerator) addIndexPolicies(svc *cloudwatchlogsSDKReader, logGroupNames []string) error {
	for _, logGroupName := range logGroupNames {
		var nextToken *string
		for {
			output, err := svc.DescribeIndexPolicies(context.TODO(), &cloudwatchlogs.DescribeIndexPoliciesInput{
				LogGroupIdentifiers: []string{logGroupName},
				NextToken:           nextToken,
			})
			if err != nil {
				if logsResourceNotFound(err) {
					break
				}
				return err
			}
			for _, policy := range output.IndexPolicies {
				if resource, ok := newLogsIndexPolicyResource(logGroupName, policy); ok {
					g.Resources = append(g.Resources, resource)
				}
			}
			nextToken = output.NextToken
			if !awsHasMorePages(nextToken) {
				break
			}
		}
	}
	return nil
}

func (g *LogsGenerator) addDeliverySources(svc *cloudwatchlogsSDKReader) error {
	p := cloudwatchlogs.NewDescribeDeliverySourcesPaginator(svc, &cloudwatchlogs.DescribeDeliverySourcesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, source := range page.DeliverySources {
			g.countUnready(source.StatusReason != types.DeliverySourceStatusReasonResourceDeleted, logsDeliverySourceResourceType, StringValue(source.Name), importreport.ReasonDeleted)
			if resource, ok := newLogsDeliverySourceResource(source); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *LogsGenerator) addDeliveryDestinations(svc *cloudwatchlogsSDKReader) error {
	p := cloudwatchlogs.NewDescribeDeliveryDestinationsPaginator(svc, &cloudwatchlogs.DescribeDeliveryDestinationsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, destination := range page.DeliveryDestinations {
			destinationName := StringValue(destination.Name)
			if resource, ok := newLogsDeliveryDestinationResource(destination); ok && g.wantsLogs("cloudwatch_log_delivery_destination") {
				g.Resources = append(g.Resources, resource)
			}
			// Reading policies needs its own permission.
			if destinationName == "" || !g.wantsLogs("cloudwatch_log_delivery_destination_policy") {
				continue
			}
			policy, err := svc.GetDeliveryDestinationPolicy(context.TODO(), &cloudwatchlogs.GetDeliveryDestinationPolicyInput{
				DeliveryDestinationName: &destinationName,
			})
			if err != nil {
				if logsResourceNotFound(err) {
					continue
				}
				return fmt.Errorf("policy of delivery destination %q: %w", destinationName, err)
			}
			if policy == nil || policy.Policy == nil {
				continue
			}
			if resource, ok := newLogsDeliveryDestinationPolicyResource(destinationName, *policy.Policy); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *LogsGenerator) addDeliveries(svc *cloudwatchlogsSDKReader) error {
	p := cloudwatchlogs.NewDescribeDeliveriesPaginator(svc, &cloudwatchlogs.DescribeDeliveriesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, delivery := range page.Deliveries {
			if resource, ok := newLogsDeliveryResource(delivery); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *LogsGenerator) addAnomalyDetectors(svc *cloudwatchlogsSDKReader) error {
	p := cloudwatchlogs.NewListLogAnomalyDetectorsPaginator(svc, &cloudwatchlogs.ListLogAnomalyDetectorsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, detector := range page.AnomalyDetectors {
			if resource, ok := newLogsAnomalyDetectorResource(detector); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *LogsGenerator) addTransformers(svc *cloudwatchlogsSDKReader, logGroups []types.LogGroup) error {
	for _, logGroup := range logGroups {
		logGroupARN := logsLogGroupARN(logGroup)
		if logGroupARN == "" {
			continue
		}
		transformer, err := svc.GetTransformer(context.TODO(), &cloudwatchlogs.GetTransformerInput{
			LogGroupIdentifier: &logGroupARN,
		})
		if err != nil {
			if logsResourceNotFound(err) {
				continue
			}
			return err
		}
		if resource, ok := newLogsTransformerResource(StringValue(logGroup.LogGroupName), logGroupARN, transformer); ok {
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

// The default scope lists account policies only. Policies attached to a log
// group are returned when that group is queried.
func (g *LogsGenerator) addResourcePolicies(svc *cloudwatchlogsSDKReader, logGroups []types.LogGroup) error {
	if err := g.addResourcePolicyPages(svc, cloudwatchlogs.DescribeResourcePoliciesInput{}); err != nil {
		return err
	}
	for _, logGroup := range logGroups {
		logGroupARN := logsLogGroupARN(logGroup)
		if logGroupARN == "" {
			continue
		}
		err := g.addResourcePolicyPages(svc, cloudwatchlogs.DescribeResourcePoliciesInput{
			PolicyScope: types.PolicyScopeResource,
			ResourceArn: &logGroupARN,
		})
		if err != nil && !logsResourceNotFound(err) {
			return err
		}
	}
	return nil
}

func (g *LogsGenerator) addResourcePolicyPages(svc *cloudwatchlogsSDKReader, input cloudwatchlogs.DescribeResourcePoliciesInput) error {
	seen := awsPageTokens{}
	for {
		output, err := svc.DescribeResourcePolicies(context.TODO(), &input)
		if err != nil {
			return err
		}
		if err := seen.check("DescribeResourcePolicies", output.NextToken, false); err != nil {
			return err
		}
		for _, policy := range output.ResourcePolicies {
			policyID, resourceName, attributes := logsResourcePolicyResource(policy)
			if policyID == "" || StringValue(policy.PolicyDocument) == "" || policyID == logsVendedDeliveryPolicy {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				policyID,
				resourceName,
				"aws_cloudwatch_log_resource_policy",
				"aws",
				attributes,
				logsAllowEmptyValues,
				map[string]interface{}{}))
		}
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *LogsGenerator) addAccountPolicies(svc *cloudwatchlogsSDKReader) error {
	for _, policyType := range logsAccountPolicyTypes {
		var nextToken *string
		for {
			output, err := svc.DescribeAccountPolicies(context.TODO(), &cloudwatchlogs.DescribeAccountPoliciesInput{
				PolicyType: policyType,
				NextToken:  nextToken,
			})
			if err != nil {
				return err
			}
			for _, policy := range output.AccountPolicies {
				policyName := StringValue(policy.PolicyName)
				if policyName == "" || StringValue(policy.PolicyDocument) == "" {
					continue
				}
				policyTypeName := string(policy.PolicyType)
				g.Resources = append(g.Resources, terraformutils.NewResource(
					policyName,
					logsResourceName(policyName, policyTypeName),
					"aws_cloudwatch_log_account_policy",
					"aws",
					map[string]string{
						"policy_name": policyName,
						"policy_type": policyTypeName,
					},
					logsAllowEmptyValues,
					map[string]interface{}{}))
			}
			nextToken = output.NextToken
			if !awsHasMorePages(nextToken) {
				break
			}
		}
	}
	return nil
}

func (g *LogsGenerator) addQueryDefinitions(svc *cloudwatchlogsSDKReader) error {
	var nextToken *string
	for {
		output, err := svc.DescribeQueryDefinitions(context.TODO(), &cloudwatchlogs.DescribeQueryDefinitionsInput{
			NextToken: nextToken,
		})
		if err != nil {
			return err
		}
		for _, queryDefinition := range output.QueryDefinitions {
			queryDefinitionID := StringValue(queryDefinition.QueryDefinitionId)
			if queryDefinitionID == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				queryDefinitionID,
				logsResourceName(StringValue(queryDefinition.Name), queryDefinitionID),
				"aws_cloudwatch_query_definition",
				"aws",
				map[string]string{
					"name": StringValue(queryDefinition.Name),
				},
				logsAllowEmptyValues,
				map[string]interface{}{}))
		}
		nextToken = output.NextToken
		if !awsHasMorePages(nextToken) {
			break
		}
	}
	return nil
}

func (g *LogsGenerator) InitialCleanup() {
	g.cleanupLogs(true)
}

func (g *LogsGenerator) PostRefreshCleanup() {
	g.cleanupLogs(false)
}

// The provider identifies a metric filter by its name, which is unique only
// within a log group. Cleanup drops repeated IDs, so clean each group apart.
func (g *LogsGenerator) cleanupLogs(initial bool) {
	if len(g.Filter) == 0 {
		return
	}
	scopes := map[string]int{}
	var parts [][]terraformutils.Resource
	for _, resource := range g.Resources {
		scope := ""
		if resource.InstanceInfo.Type == "aws_cloudwatch_log_metric_filter" && resource.InstanceState != nil {
			scope = resource.InstanceState.Attributes["log_group_name"]
		}
		index, ok := scopes[scope]
		if !ok {
			index = len(parts)
			scopes[scope] = index
			parts = append(parts, nil)
		}
		parts[index] = append(parts[index], resource)
	}
	g.Resources = nil
	for _, part := range parts {
		service := terraformutils.Service{Filter: g.Filter, Resources: part}
		terraformutils.FilterCleanup(&service, initial)
		g.Resources = append(g.Resources, service.Resources...)
	}
}

func (g *LogsGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		// Refresh reports zero for unlimited retention. The Delivery class has a
		// fixed retention, which the provider ignores and rejects if configured.
		if resource.Item["retention_in_days"] == "0" ||
			resource.InstanceState.Attributes["log_group_class"] == string(types.LogGroupClassDelivery) {
			delete(resource.Item, "retention_in_days")
		}
	}
	// Grok patterns and policy variables look like Terraform templates.
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}

func logsResourceName(parts ...string) string {
	var name string
	for _, part := range parts {
		if part == "" {
			continue
		}
		if name != "" {
			name += "_"
		}
		name += part
	}
	return name
}

func logsResourceNotFound(err error) bool {
	var notFound *types.ResourceNotFoundException
	return errors.As(err, &notFound)
}

func logsResourcePolicyResource(policy types.ResourcePolicy) (string, string, map[string]string) {
	if policy.PolicyScope == types.PolicyScopeResource {
		resourceArn := StringValue(policy.ResourceArn)
		if resourceArn == "" {
			return "", "", nil
		}
		return resourceArn, logsResourceName(StringValue(policy.PolicyName), resourceArn), map[string]string{
			"policy_scope": string(types.PolicyScopeResource),
			"resource_arn": resourceArn,
		}
	}

	policyName := StringValue(policy.PolicyName)
	if policyName == "" {
		return "", "", nil
	}
	return policyName, policyName, map[string]string{
		"policy_name": policyName,
	}
}

func newLogsDestinationPolicyResource(destination types.Destination) (terraformutils.Resource, bool) {
	destinationName := StringValue(destination.DestinationName)
	if destinationName == "" || StringValue(destination.AccessPolicy) == "" {
		return terraformutils.Resource{}, false
	}

	return terraformutils.NewResource(
		destinationName,
		destinationName,
		logsDestinationPolicyResourceType,
		"aws",
		map[string]string{
			"destination_name": destinationName,
		},
		logsAllowEmptyValues,
		map[string]interface{}{}), true
}

func newLogsIndexPolicyResource(logGroupName string, policy types.IndexPolicy) (terraformutils.Resource, bool) {
	if logGroupName == "" || StringValue(policy.PolicyDocument) == "" {
		return terraformutils.Resource{}, false
	}
	if policy.Source != "" && policy.Source != types.IndexSourceLogGroup {
		return terraformutils.Resource{}, false
	}

	return terraformutils.NewResource(
		logGroupName,
		logGroupName,
		logsIndexPolicyResourceType,
		"aws",
		map[string]string{
			"log_group_name": logGroupName,
		},
		logsAllowEmptyValues,
		map[string]interface{}{}), true
}

func newLogsDeliverySourceResource(source types.DeliverySource) (terraformutils.Resource, bool) {
	if !logsDeliverySourceImportable(source) {
		return terraformutils.Resource{}, false
	}

	sourceName := StringValue(source.Name)
	resourceArn := source.ResourceArns[0]
	return terraformutils.NewResource(
		sourceName,
		logsDeliveryResourceName("delivery_source", sourceName),
		logsDeliverySourceResourceType,
		"aws",
		map[string]string{
			"log_type":     StringValue(source.LogType),
			"name":         sourceName,
			"resource_arn": resourceArn,
		},
		logsAllowEmptyValues,
		map[string]interface{}{}), true
}

func logsDeliverySourceImportable(source types.DeliverySource) bool {
	if StringValue(source.Name) == "" || StringValue(source.LogType) == "" || len(source.ResourceArns) == 0 || source.ResourceArns[0] == "" {
		return false
	}
	return source.StatusReason != types.DeliverySourceStatusReasonResourceDeleted
}

func newLogsDeliveryDestinationResource(destination types.DeliveryDestination) (terraformutils.Resource, bool) {
	destinationName := StringValue(destination.Name)
	if destinationName == "" {
		return terraformutils.Resource{}, false
	}

	return terraformutils.NewResource(
		destinationName,
		logsDeliveryResourceName("delivery_destination", destinationName),
		logsDeliveryDestinationResourceType,
		"aws",
		map[string]string{
			"name": destinationName,
		},
		logsAllowEmptyValues,
		map[string]interface{}{}), true
}

func newLogsDeliveryDestinationPolicyResource(destinationName string, policy types.Policy) (terraformutils.Resource, bool) {
	if destinationName == "" || StringValue(policy.DeliveryDestinationPolicy) == "" {
		return terraformutils.Resource{}, false
	}

	return terraformutils.NewResource(
		destinationName,
		logsDeliveryResourceName("delivery_destination_policy", destinationName),
		logsDeliveryDestinationPolicyResourceType,
		"aws",
		map[string]string{
			"delivery_destination_name":   destinationName,
			"delivery_destination_policy": StringValue(policy.DeliveryDestinationPolicy),
		},
		logsAllowEmptyValues,
		map[string]interface{}{}), true
}

func newLogsDeliveryResource(delivery types.Delivery) (terraformutils.Resource, bool) {
	deliveryID := StringValue(delivery.Id)
	deliverySourceName := StringValue(delivery.DeliverySourceName)
	deliveryDestinationArn := StringValue(delivery.DeliveryDestinationArn)
	if deliveryID == "" || deliverySourceName == "" || deliveryDestinationArn == "" {
		return terraformutils.Resource{}, false
	}

	return terraformutils.NewResource(
		deliveryID,
		logsDeliveryResourceName("delivery", deliveryID),
		logsDeliveryResourceType,
		"aws",
		map[string]string{
			"delivery_destination_arn": deliveryDestinationArn,
			"delivery_source_name":     deliverySourceName,
		},
		logsAllowEmptyValues,
		map[string]interface{}{}), true
}

func logsDeliveryResourceName(parts ...string) string {
	return logsResourceNameWithLengths(parts...)
}

func logsResourceNameWithLengths(parts ...string) string {
	var name string
	for _, part := range parts {
		if part == "" {
			continue
		}
		if name != "" {
			name += "_"
		}
		name += fmt.Sprintf("%d_%s", len(part), part)
	}
	return name
}

func newLogsAnomalyDetectorResource(detector types.AnomalyDetector) (terraformutils.Resource, bool) {
	detectorARN := StringValue(detector.AnomalyDetectorArn)
	enabled, ok := logsAnomalyDetectorEnabledValue(detector.AnomalyDetectorStatus)
	if !ok || detectorARN == "" || !logsStringListValuesComplete(detector.LogGroupArnList) {
		return terraformutils.Resource{}, false
	}

	attributes := map[string]string{
		"arn":     detectorARN,
		"enabled": strconv.FormatBool(enabled),
	}
	for key, value := range logsStringListAttributes("log_group_arn_list", detector.LogGroupArnList) {
		attributes[key] = value
	}

	resource := terraformutils.NewResource(
		detectorARN,
		logsAnomalyDetectorResourceName(StringValue(detector.DetectorName), detectorARN),
		logsAnomalyDetectorResourceType,
		"aws",
		attributes,
		logsAllowEmptyValues,
		map[string]interface{}{})
	if resource.InstanceState.Meta == nil {
		resource.InstanceState.Meta = map[string]interface{}{}
	}
	resource.InstanceState.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh] = true
	return resource, true
}

func logsAnomalyDetectorEnabledValue(status types.AnomalyDetectorStatus) (bool, bool) {
	switch status {
	case "":
		return false, false
	case types.AnomalyDetectorStatusDeleted:
		return false, false
	case types.AnomalyDetectorStatusPaused:
		return false, true
	default:
		return true, true
	}
}

func logsAnomalyDetectorResourceName(detectorName, detectorARN string) string {
	return logsResourceNameWithLengths("anomaly_detector", detectorName, detectorARN)
}

func newLogsTransformerResource(logGroupName, logGroupARN string, transformer *cloudwatchlogs.GetTransformerOutput) (terraformutils.Resource, bool) {
	if logGroupARN == "" || transformer == nil || len(transformer.TransformerConfig) == 0 {
		return terraformutils.Resource{}, false
	}

	attributes := map[string]string{
		"log_group_arn": logGroupARN,
	}
	for key, value := range logsTransformerConfigAttributes(transformer.TransformerConfig) {
		attributes[key] = value
	}

	resource := terraformutils.NewResource(
		logGroupARN,
		logsTransformerResourceName(logGroupName, logGroupARN),
		logsTransformerResourceType,
		"aws",
		attributes,
		logsAllowEmptyValues,
		map[string]interface{}{})
	if resource.InstanceState.Meta == nil {
		resource.InstanceState.Meta = map[string]interface{}{}
	}
	resource.InstanceState.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh] = true
	return resource, true
}

func logsLogGroupARN(logGroup types.LogGroup) string {
	if logGroupARN := StringValue(logGroup.LogGroupArn); logGroupARN != "" {
		return logGroupARN
	}
	return strings.TrimSuffix(StringValue(logGroup.Arn), ":*")
}

func logsTransformerResourceName(logGroupName, logGroupARN string) string {
	return logsResourceNameWithLengths("transformer", logGroupName, logGroupARN)
}

func logsTransformerConfigAttributes(processors []types.Processor) map[string]string {
	attributes := map[string]string{
		"transformer_config.#": strconv.Itoa(len(processors)),
	}
	for i, processor := range processors {
		logsFlattenTransformerValue(reflect.ValueOf(processor), fmt.Sprintf("transformer_config.%d", i), attributes)
	}
	return attributes
}

func logsFlattenTransformerValue(value reflect.Value, path string, attributes map[string]string) {
	value = logsIndirectTransformerValue(value)
	if !value.IsValid() {
		return
	}
	switch value.Kind() {
	case reflect.Struct:
		valueType := value.Type()
		for i := 0; i < value.NumField(); i++ {
			field := valueType.Field(i)
			if field.PkgPath != "" {
				continue
			}
			fieldValue := value.Field(i)
			if logsTransformerValueEmpty(fieldValue) {
				continue
			}
			logsFlattenTransformerField(fieldValue, path+"."+logsTransformerFieldName(field.Name), attributes)
		}
	case reflect.String:
		if value.String() != "" {
			attributes[path] = value.String()
		}
	case reflect.Bool:
		attributes[path] = strconv.FormatBool(value.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if value.Int() != 0 {
			attributes[path] = strconv.FormatInt(value.Int(), 10)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if value.Uint() != 0 {
			attributes[path] = strconv.FormatUint(value.Uint(), 10)
		}
	case reflect.Float32, reflect.Float64:
		if value.Float() != 0 {
			attributes[path] = strconv.FormatFloat(value.Float(), 'f', -1, value.Type().Bits())
		}
	}
}

func logsFlattenTransformerField(value reflect.Value, path string, attributes map[string]string) {
	value = logsIndirectTransformerValue(value)
	if !value.IsValid() {
		return
	}
	switch value.Kind() {
	case reflect.Struct:
		attributes[path+".#"] = "1"
		logsFlattenTransformerValue(value, path+".0", attributes)
	case reflect.Slice:
		attributes[path+".#"] = strconv.Itoa(value.Len())
		for i := 0; i < value.Len(); i++ {
			logsFlattenTransformerValue(value.Index(i), fmt.Sprintf("%s.%d", path, i), attributes)
		}
	default:
		logsFlattenTransformerValue(value, path, attributes)
	}
}

func logsIndirectTransformerValue(value reflect.Value) reflect.Value {
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return reflect.Value{}
		}
		value = value.Elem()
	}
	return value
}

func logsTransformerValueEmpty(value reflect.Value) bool {
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		return value.IsNil()
	case reflect.Slice, reflect.Map:
		return value.Len() == 0
	case reflect.String:
		return value.String() == ""
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return value.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return value.Float() == 0
	default:
		return false
	}
}

func logsTransformerFieldName(name string) string {
	if name == "Entries" {
		return "entry"
	}
	return strcase.ToSnake(name)
}

func logsStringListAttributes(name string, values []string) map[string]string {
	attributes := map[string]string{
		name + ".#": strconv.Itoa(len(values)),
	}
	for i, value := range values {
		attributes[fmt.Sprintf("%s.%d", name, i)] = value
	}
	return attributes
}

func logsStringListValuesComplete(values []string) bool {
	if len(values) == 0 {
		return false
	}
	for _, value := range values {
		if value == "" {
			return false
		}
	}
	return true
}
