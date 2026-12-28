// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/applicationautoscaling"
	scalingtypes "github.com/aws/aws-sdk-go-v2/service/applicationautoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dynamodbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var dynamodbAllowEmptyValues = []string{"tags."}

type DynamoDbGenerator struct {
	AWSService
	// Capacity fields that Application Auto Scaling changes, by table name.
	autoscaled map[string][]string
}

type dynamodbTableReference struct {
	name        string
	tableARN    string
	streamARN   string
	provisioned bool
}

func (g *DynamoDbGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*dynamodbSDKReader)(dynamodb.NewFromConfig(config))

	tables, err := g.loadTables(svc)
	if err != nil {
		return err
	}
	if g.wants("dynamodb_table") {
		if err := g.loadAutoscaledCapacity((*applicationautoscalingSDKReader)(applicationautoscaling.NewFromConfig(config)), tables); err != nil {
			return fmt.Errorf("reading scalable targets of DynamoDB tables: %w", err)
		}
	}
	for _, loader := range []struct {
		kind string
		load func() error
	}{
		{"dynamodb_global_table", func() error { return g.loadGlobalTables(svc) }},
		{"dynamodb_kinesis_streaming_destination", func() error { return g.loadKinesisStreamingDestinations(svc, tables) }},
		{"dynamodb_resource_policy", func() error { return g.loadResourcePolicies(svc, tables) }},
		{"dynamodb_table_export", func() error { return g.loadTableExports(svc) }},
		{"dynamodb_contributor_insights", func() error {
			account, err := g.getAccountNumber(config)
			if err != nil {
				return err
			}
			return g.loadContributorInsights(svc, StringValue(account))
		}},
	} {
		if !g.wants(loader.kind) {
			continue
		}
		// Some partitions and regions do not offer every DynamoDB feature.
		err := loader.load()
		if dynamodbOperationUnknown(err) {
			err = g.skipOptional("DynamoDB "+loader.kind, err, "aws_"+loader.kind)
		}
		if err != nil {
			return fmt.Errorf("discovering %s: %w", loader.kind, err)
		}
	}
	return nil
}

func (g *DynamoDbGenerator) wants(types ...string) bool {
	return awsWantsTypes(g.Filter, "dynamodb_", types...)
}

func (g *DynamoDbGenerator) loadTables(svc *dynamodbSDKReader) ([]dynamodbTableReference, error) {
	emit := g.wants("dynamodb_table")
	policies := g.wants("dynamodb_resource_policy")
	if !emit && !policies && !g.wants("dynamodb_kinesis_streaming_destination") {
		return nil, nil
	}
	ids := awsTypedIDFilterValues(g.Filter, "dynamodb_table")
	var tables []dynamodbTableReference
	seen := awsPageTokens{}
	p := dynamodb.NewListTablesPaginator(svc, &dynamodb.ListTablesInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		if err := seen.check("ListTables", page.LastEvaluatedTableName, false); err != nil {
			return nil, err
		}
		for _, tableName := range page.TableNames {
			if tableName == "" {
				continue
			}
			selected := emit && awsIDFilterAllows(ids, tableName)
			table := dynamodbTableReference{name: tableName}
			if selected || (policies && g.selectsPolicyTable(tableName)) {
				described, exists, err := describeDynamoDBTable(svc, tableName)
				if err != nil {
					return nil, err
				}
				if !exists {
					g.countUnready(!selected, "aws_dynamodb_table", tableName, importreport.ReasonDeleted)
					continue
				}
				table = described
			}
			table.provisioned = table.provisioned && selected
			tables = append(tables, table)
			if selected {
				g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewSimpleResource(
					tableName,
					tableName,
					"aws_dynamodb_table",
					"aws",
					dynamodbAllowEmptyValues,
				), tableName))
			}
		}
	}
	return tables, nil
}

// Policy ARNs name their table: arn:...:table/name[/stream/label].
func (g *DynamoDbGenerator) selectsPolicyTable(name string) bool {
	for _, field := range []string{"id", "resource_arn"} {
		arns := awsTypedFilterValues(g.Filter, "dynamodb_resource_policy", field)
		selected := len(arns) == 0
		for arn := range arns {
			_, table, _ := strings.Cut(arn, ":table/")
			table, _, _ = strings.Cut(table, "/")
			selected = selected || table == name
		}
		if !selected {
			return false
		}
	}
	return true
}

// A table can be deleted between listing and describing it.
func describeDynamoDBTable(svc *dynamodbSDKReader, name string) (dynamodbTableReference, bool, error) {
	table := dynamodbTableReference{name: name}
	output, err := svc.DescribeTable(context.TODO(), &dynamodb.DescribeTableInput{TableName: &name})
	if err != nil {
		var missing *dynamodbtypes.ResourceNotFoundException
		if errors.As(err, &missing) {
			return table, false, nil
		}
		return table, false, err
	}
	if output == nil || output.Table == nil {
		return table, false, fmt.Errorf("DescribeTable returned no description of %s", name)
	}
	if output.Table.TableStatus == dynamodbtypes.TableStatusDeleting {
		return table, false, nil
	}
	table.tableARN = StringValue(output.Table.TableArn)
	table.streamARN = StringValue(output.Table.LatestStreamArn)
	billing := output.Table.BillingModeSummary
	table.provisioned = billing == nil || billing.BillingMode != dynamodbtypes.BillingModePayPerRequest
	return table, true, nil
}

func (g *DynamoDbGenerator) loadAutoscaledCapacity(svc applicationautoscaling.DescribeScalableTargetsAPIClient, tables []dynamodbTableReference) error {
	g.autoscaled = map[string][]string{}
	if !slices.ContainsFunc(tables, func(t dynamodbTableReference) bool { return t.provisioned }) {
		return nil
	}
	fields := map[scalingtypes.ScalableDimension]string{
		scalingtypes.ScalableDimensionDynamoDBTableReadCapacityUnits:  "read_capacity",
		scalingtypes.ScalableDimensionDynamoDBTableWriteCapacityUnits: "write_capacity",
	}
	return eachScalableTarget(svc, scalingtypes.ServiceNamespaceDynamodb, func(target scalingtypes.ScalableTarget) {
		name, ok := strings.CutPrefix(StringValue(target.ResourceId), "table/")
		if field := fields[target.ScalableDimension]; ok && field != "" {
			g.autoscaled[name] = append(g.autoscaled[name], field)
		}
	})
}

func (g *DynamoDbGenerator) loadGlobalTables(svc *dynamodbSDKReader) error {
	input := &dynamodb.ListGlobalTablesInput{}
	seen := awsPageTokens{}
	for {
		output, err := svc.ListGlobalTables(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("ListGlobalTables", output.LastEvaluatedGlobalTableName, false); err != nil {
			return err
		}
		for _, table := range output.GlobalTables {
			tableName := StringValue(table.GlobalTableName)
			if tableName == "" {
				continue
			}
			status, err := dynamodbGlobalTableStatus(svc, tableName)
			if err != nil {
				return err
			}
			if !dynamodbGlobalTableStatusImportable(status) {
				g.countUnready(false, "aws_dynamodb_global_table", tableName, awsStateReason(string(status)))
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				tableName,
				tableName,
				"aws_dynamodb_global_table",
				"aws",
				dynamodbAllowEmptyValues,
			))
		}
		input.ExclusiveStartGlobalTableName = output.LastEvaluatedGlobalTableName
		if !awsHasMorePages(input.ExclusiveStartGlobalTableName) {
			break
		}
	}
	return nil
}

// A table that is gone by now counts as being deleted.
func dynamodbGlobalTableStatus(svc *dynamodbSDKReader, tableName string) (dynamodbtypes.GlobalTableStatus, error) {
	output, err := svc.DescribeGlobalTable(context.TODO(), &dynamodb.DescribeGlobalTableInput{GlobalTableName: &tableName})
	if err != nil {
		var missing *dynamodbtypes.GlobalTableNotFoundException
		if errors.As(err, &missing) {
			return dynamodbtypes.GlobalTableStatusDeleting, nil
		}
		return "", err
	}
	if output == nil || output.GlobalTableDescription == nil {
		return "", fmt.Errorf("DescribeGlobalTable returned no description of %s", tableName)
	}
	return output.GlobalTableDescription.GlobalTableStatus, nil
}

func (g *DynamoDbGenerator) loadContributorInsights(svc *dynamodbSDKReader, accountID string) error {
	p := dynamodb.NewListContributorInsightsPaginator(svc, &dynamodb.ListContributorInsightsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListContributorInsights", page.NextToken, false); err != nil {
			return err
		}
		for _, summary := range page.ContributorInsightsSummaries {
			tableName := StringValue(summary.TableName)
			indexName := StringValue(summary.IndexName)
			// Tables without contributor insights are listed as disabled.
			switch summary.ContributorInsightsStatus {
			case dynamodbtypes.ContributorInsightsStatusEnabling, dynamodbtypes.ContributorInsightsStatusFailed:
				g.countUnready(tableName == "", "aws_dynamodb_contributor_insights", dynamodbContributorInsightsImportID(tableName, indexName, accountID), importreport.ReasonNotReady)
			case dynamodbtypes.ContributorInsightsStatusDisabling:
				g.countUnready(tableName == "", "aws_dynamodb_contributor_insights", dynamodbContributorInsightsImportID(tableName, indexName, accountID), importreport.ReasonDeleted)
			}
			if tableName == "" || !dynamodbContributorInsightsImportable(summary) {
				continue
			}
			attributes := map[string]string{"table_name": tableName}
			if indexName != "" {
				attributes["index_name"] = indexName
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				dynamodbContributorInsightsImportID(tableName, indexName, accountID),
				dynamodbResourceName(tableName, indexName, "contributor-insights"),
				"aws_dynamodb_contributor_insights",
				"aws",
				attributes,
				dynamodbAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *DynamoDbGenerator) wantsTableChild(kind, table string) bool {
	if !awsIDFilterAllows(awsTypedFilterValues(g.Filter, kind, "table_name"), table) {
		return false
	}
	ids := awsTypedIDFilterValues(g.Filter, kind)
	for id := range ids {
		if name, _, _ := strings.Cut(id, ","); name == table {
			return true
		}
	}
	return len(ids) == 0
}

func (g *DynamoDbGenerator) loadKinesisStreamingDestinations(svc *dynamodbSDKReader, tables []dynamodbTableReference) error {
	for _, table := range tables {
		if !g.wantsTableChild("dynamodb_kinesis_streaming_destination", table.name) {
			continue
		}
		output, err := svc.DescribeKinesisStreamingDestination(context.TODO(), &dynamodb.DescribeKinesisStreamingDestinationInput{
			TableName: &table.name,
		})
		if err != nil {
			var missing *dynamodbtypes.ResourceNotFoundException
			if errors.As(err, &missing) {
				continue
			}
			return err
		}
		if output == nil {
			continue
		}
		for _, destination := range output.KinesisDataStreamDestinations {
			streamARN := StringValue(destination.StreamArn)
			if streamARN != "" && !dynamodbKinesisStreamingDestinationImportable(destination) {
				reason := importreport.ReasonNotReady
				if destination.DestinationStatus == dynamodbtypes.DestinationStatusDisabling || destination.DestinationStatus == dynamodbtypes.DestinationStatusDisabled {
					reason = importreport.ReasonDeleted
				}
				g.countUnready(false, "aws_dynamodb_kinesis_streaming_destination", dynamodbKinesisStreamingDestinationImportID(table.name, streamARN), reason)
			}
			if streamARN == "" || !dynamodbKinesisStreamingDestinationImportable(destination) {
				continue
			}
			attributes := map[string]string{
				"stream_arn": streamARN,
				"table_name": table.name,
			}
			if precision := string(destination.ApproximateCreationDateTimePrecision); precision != "" {
				attributes["approximate_creation_date_time_precision"] = precision
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				dynamodbKinesisStreamingDestinationImportID(table.name, streamARN),
				dynamodbResourceName(table.name, arnLastSegment(streamARN, "/")),
				"aws_dynamodb_kinesis_streaming_destination",
				"aws",
				attributes,
				dynamodbAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *DynamoDbGenerator) loadResourcePolicies(svc *dynamodbSDKReader, tables []dynamodbTableReference) error {
	ids := awsTypedIDFilterValues(g.Filter, "dynamodb_resource_policy")
	arns := awsTypedFilterValues(g.Filter, "dynamodb_resource_policy", "resource_arn")
	for _, table := range tables {
		for _, resource := range table.resourcePolicyTargets() {
			if !awsIDFilterAllows(ids, resource.arn) || !awsIDFilterAllows(arns, resource.arn) {
				continue
			}
			output, err := svc.GetResourcePolicy(context.TODO(), &dynamodb.GetResourcePolicyInput{ResourceArn: &resource.arn})
			if err != nil {
				if dynamodbResourcePolicyMissing(err) {
					continue
				}
				return err
			}
			if output == nil {
				continue
			}
			policy := StringValue(output.Policy)
			if policy == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				resource.arn,
				dynamodbResourceName(resource.name, "policy"),
				"aws_dynamodb_resource_policy",
				"aws",
				map[string]string{
					"policy":       policy,
					"resource_arn": resource.arn,
					// Not readable; seed the provider's default.
					"confirm_remove_self_resource_access": "false",
				},
				dynamodbAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

type dynamodbResourcePolicyTarget struct {
	name string
	arn  string
}

func (table dynamodbTableReference) resourcePolicyTargets() []dynamodbResourcePolicyTarget {
	var targets []dynamodbResourcePolicyTarget
	if table.tableARN != "" {
		targets = append(targets, dynamodbResourcePolicyTarget{name: table.name, arn: table.tableARN})
	}
	if table.streamARN != "" {
		targets = append(targets, dynamodbResourcePolicyTarget{name: dynamodbResourceName(table.name, "stream"), arn: table.streamARN})
	}
	return targets
}

func (g *DynamoDbGenerator) loadTableExports(svc *dynamodbSDKReader) error {
	p := dynamodb.NewListExportsPaginator(svc, &dynamodb.ListExportsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListExports", page.NextToken, false); err != nil {
			return err
		}
		for _, export := range page.ExportSummaries {
			exportARN := StringValue(export.ExportArn)
			g.countUnready(dynamodbTableExportImportable(export), "aws_dynamodb_table_export", exportARN, awsStateReason(string(export.ExportStatus)))
			if exportARN == "" || !dynamodbTableExportImportable(export) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				exportARN,
				dynamodbResourceName(arnLastSegment(exportARN, "/")),
				"aws_dynamodb_table_export",
				"aws",
				dynamodbAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *DynamoDbGenerator) PostConvertHook() error {
	// Policy variables such as ${aws:PrincipalTag/team} are not expressions.
	// Keep the policy a plain string: this provider resource plans an update
	// for any difference in whitespace, which a heredoc would introduce.
	terraformutils.EscapeResourceLiterals(g.Resources)
	removeComputedTags(g.Resources)
	for i := range g.Resources {
		r := &g.Resources[i]
		if r.InstanceInfo.Type != "aws_dynamodb_table" {
			continue
		}
		g.normalizeTable(r)
		if err := normalizeAWSResourceTimeouts(r); err != nil {
			return err
		}
	}
	return nil
}

// Refresh reports values that the provider computes but does not accept as
// input, or that another owner changes. All of these are optional.
func (g *DynamoDbGenerator) normalizeTable(r *terraformutils.Resource) {
	attributes := r.InstanceState.Attributes
	if attributes["ttl.0.enabled"] == "false" {
		delete(r.Item, "ttl")
	}
	// The recovery period is zero, and invalid, while recovery is disabled.
	if attributes["point_in_time_recovery.0.enabled"] == "false" {
		for _, recovery := range dynamodbBlocks(r.Item["point_in_time_recovery"]) {
			delete(recovery, "recovery_period_in_days")
		}
	}
	// DynamoDB raises warm throughput with traffic and the provider rejects
	// a configured value below the current one.
	delete(r.Item, "warm_throughput")
	for _, index := range dynamodbBlocks(r.Item["global_secondary_index"]) {
		delete(index, "warm_throughput")
		if len(dynamodbBlocks(index["key_schema"])) != 0 {
			// Deprecated equivalents; the provider accepts only one form.
			delete(index, "hash_key")
			delete(index, "range_key")
		}
	}
	if attributes["billing_mode"] == string(dynamodbtypes.BillingModePayPerRequest) {
		// Zero capacity still conflicts with on_demand_throughput.
		delete(r.Item, "read_capacity")
		delete(r.Item, "write_capacity")
	}
	for _, field := range g.autoscaled[r.InstanceState.ID] {
		delete(r.Item, field)
	}
}

func dynamodbBlocks(value any) []map[string]any {
	list, _ := value.([]any)
	blocks := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if block, ok := item.(map[string]any); ok {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

func dynamodbContributorInsightsImportID(tableName, indexName, accountID string) string {
	return fmt.Sprintf("name:%s/index:%s/%s", tableName, indexName, accountID)
}

func dynamodbKinesisStreamingDestinationImportID(tableName, streamARN string) string {
	return strings.Join([]string{tableName, streamARN}, ",")
}

func dynamodbResourceName(parts ...string) string {
	var cleanParts []string
	for _, part := range parts {
		if part != "" {
			cleanParts = append(cleanParts, part)
		}
	}
	if len(cleanParts) == 0 {
		return "dynamodb_resource"
	}
	return strings.Join(cleanParts, "/")
}

func dynamodbContributorInsightsImportable(summary dynamodbtypes.ContributorInsightsSummary) bool {
	return summary.ContributorInsightsStatus == dynamodbtypes.ContributorInsightsStatusEnabled
}

func dynamodbKinesisStreamingDestinationImportable(destination dynamodbtypes.KinesisDataStreamDestination) bool {
	return destination.DestinationStatus == dynamodbtypes.DestinationStatusActive
}

func dynamodbTableExportImportable(export dynamodbtypes.ExportSummary) bool {
	return export.ExportStatus != "" && export.ExportStatus != dynamodbtypes.ExportStatusInProgress
}

func dynamodbGlobalTableStatusImportable(status dynamodbtypes.GlobalTableStatus) bool {
	return status == dynamodbtypes.GlobalTableStatusActive
}

func dynamodbResourcePolicyMissing(err error) bool {
	var policyNotFound *dynamodbtypes.PolicyNotFoundException
	var resourceNotFound *dynamodbtypes.ResourceNotFoundException
	return errors.As(err, &policyNotFound) || errors.As(err, &resourceNotFound)
}

func dynamodbOperationUnknown(err error) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "UnknownOperationException"
}
