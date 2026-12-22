// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/chenrui333/terraformer/terraformutils"
)

func logsTestReader(t *testing.T, respond func(string, map[string]any) (any, string)) *cloudwatchlogsSDKReader {
	return (*cloudwatchlogsSDKReader)(cloudwatchlogs.NewFromConfig(awsJSONConfig(t, respond)))
}

func TestLogsDiscoveryScopesChildrenAndPolicies(t *testing.T) {
	const prefix = "arn:aws:logs:us-east-1:123456789012:log-group:"
	svc := logsTestReader(t, func(operation string, request map[string]any) (any, string) {
		switch operation {
		case "DescribeLogGroups":
			return map[string]any{"logGroups": []any{
				map[string]any{"logGroupName": "app", "arn": prefix + "app:*", "logGroupClass": "STANDARD"},
				map[string]any{"logGroupName": "gone", "arn": prefix + "gone:*"},
				map[string]any{"logGroupName": "cold", "arn": prefix + "cold:*", "logGroupClass": "INFREQUENT_ACCESS"},
			}}, ""
		case "DescribeSubscriptionFilters":
			switch request["logGroupName"] {
			case "gone":
				return nil, "ResourceNotFoundException"
			case "cold":
				t.Error("queried subscriptions of a class without them")
			}
			return map[string]any{"subscriptionFilters": []any{map[string]any{"filterName": "ship"}}}, ""
		case "DescribeResourcePolicies":
			if request["policyScope"] == nil {
				return map[string]any{"resourcePolicies": []any{
					map[string]any{"policyName": "AWSLogDeliveryWrite20150319", "policyDocument": "{}"},
					map[string]any{"policyName": "custom", "policyDocument": "{}"},
				}}, ""
			}
			if request["resourceArn"] == prefix+"app" {
				return map[string]any{"resourcePolicies": []any{map[string]any{
					"resourceArn": prefix + "app", "policyScope": "RESOURCE", "policyDocument": "{}"}}}, ""
			}
			return map[string]any{}, ""
		}
		return nil, "UnexpectedOperation"
	})
	g := &LogsGenerator{}
	g.Filter = []terraformutils.ResourceFilter{
		{ServiceName: "cloudwatch_log_subscription_filter"}, {ServiceName: "cloudwatch_log_resource_policy"}}
	if err := g.loadLogs(svc); err != nil {
		t.Fatal(err)
	}
	if got := awsResourceIDs(g.Resources, "aws_cloudwatch_log_subscription_filter"); !slices.Equal(got, []string{"app|ship"}) {
		t.Errorf("subscription filters = %v", got)
	}
	if got := awsResourceIDs(g.Resources, "aws_cloudwatch_log_resource_policy"); !slices.Equal(got, []string{prefix + "app", "custom"}) {
		t.Errorf("resource policies = %v", got)
	}
	if got := awsResourceIDs(g.Resources, "aws_cloudwatch_log_group"); got != nil {
		t.Errorf("unselected log groups = %v", got)
	}
}

func TestLogsDiscoveryFailsOnChildErrors(t *testing.T) {
	for code, wantErr := range map[string]bool{"AccessDeniedException": true, "UnknownOperationException": false} {
		svc := logsTestReader(t, func(string, map[string]any) (any, string) { return nil, code })
		g := &LogsGenerator{}
		g.Filter = []terraformutils.ResourceFilter{{ServiceName: "cloudwatch_log_metric_filter"}}
		err := g.loadLogs(svc)
		if (err != nil) != wantErr || (wantErr && !strings.Contains(err.Error(), "metric filters")) {
			t.Errorf("%s: loadLogs() error = %v", code, err)
		}
	}
}

func TestLogsDeliveryPolicyReadsFollowTypeFilter(t *testing.T) {
	const destinations, policies = "cloudwatch_log_delivery_destination", "cloudwatch_log_delivery_destination_policy"
	svc := logsTestReader(t, func(operation string, _ map[string]any) (any, string) {
		if operation == "DescribeDeliveryDestinations" {
			return map[string]any{"deliveryDestinations": []any{map[string]any{"name": "archive"}}}, ""
		}
		return nil, "AccessDeniedException"
	})
	for kind, wantErr := range map[string]bool{destinations: false, policies: true} {
		g := &LogsGenerator{}
		g.Filter = []terraformutils.ResourceFilter{{ServiceName: kind}}
		if err := g.loadLogs(svc); (err != nil) != wantErr {
			t.Errorf("%s: loadLogs() error = %v, want error %t", kind, err, wantErr)
		}
		if got := len(awsResourceIDs(g.Resources, "aws_"+destinations)); (got == 1) != (kind == destinations) {
			t.Errorf("%s: imported %d delivery destinations", kind, got)
		}
	}
}

func TestLogsCleanupKeepsEqualFilterNamesOfDifferentGroups(t *testing.T) {
	g := &LogsGenerator{}
	for _, group := range []string{"app", "worker", "app"} {
		g.Resources = append(g.Resources, terraformutils.NewResource("errors", group, "aws_cloudwatch_log_metric_filter", "aws",
			map[string]string{"log_group_name": group}, nil, nil))
	}
	g.Filter = []terraformutils.ResourceFilter{
		{ServiceName: "cloudwatch_log_metric_filter", FieldPath: "id", AcceptableValues: []string{"errors"}}}
	g.InitialCleanup()
	if len(g.Resources) != 2 {
		t.Fatalf("resources = %d, want one filter per log group", len(g.Resources))
	}
}

func TestLogsConversionDropsUnusableRetention(t *testing.T) {
	g := &LogsGenerator{}
	for class, retention := range map[string]string{"STANDARD": "0", "DELIVERY": "2"} {
		r := terraformutils.NewResource(class, class, "aws_cloudwatch_log_group", "aws",
			map[string]string{"log_group_class": class}, nil, nil)
		r.Item = map[string]any{"retention_in_days": retention}
		g.Resources = append(g.Resources, r)
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	for _, r := range g.Resources {
		if _, ok := r.Item["retention_in_days"]; ok {
			t.Errorf("%s retention retained", r.InstanceState.ID)
		}
	}
}
