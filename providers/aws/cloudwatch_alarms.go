// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

const targetTrackingAlarmDescription = "DO NOT EDIT OR DELETE. For TargetTrackingScaling policy"

func (g *CloudWatchGenerator) wantsCloudWatch(kinds ...string) bool {
	return selectsAWSResource(g.Filter, []string{
		"cloudwatch_metric_alarm", "cloudwatch_composite_alarm", "cloudwatch_dashboard", "cloudwatch_event_",
	}, kinds...)
}

func (g *CloudWatchGenerator) loadAlarms(svc *cloudwatch.Client) error {
	var kinds []types.AlarmType
	if g.wantsCloudWatch("cloudwatch_composite_alarm") {
		kinds = append(kinds, types.AlarmTypeCompositeAlarm)
	}
	if g.wantsCloudWatch("cloudwatch_metric_alarm") {
		kinds = append(kinds, types.AlarmTypeMetricAlarm)
	}
	if len(kinds) == 0 {
		return nil
	}
	seen := awsPageTokens{}
	input := &cloudwatch.DescribeAlarmsInput{AlarmTypes: kinds}
	for {
		page, err := svc.DescribeAlarms(context.TODO(), input)
		if err != nil {
			return fmt.Errorf("describe CloudWatch alarms: %w", err)
		}
		if err := seen.check("DescribeAlarms", page.NextToken, false); err != nil {
			return err
		}
		for _, alarm := range page.MetricAlarms {
			if !targetTrackingAlarm(alarm) {
				g.addCloudWatchResource(StringValue(alarm.AlarmName), "aws_cloudwatch_metric_alarm")
			}
		}
		for _, alarm := range page.CompositeAlarms {
			g.addCloudWatchResource(StringValue(alarm.AlarmName), "aws_cloudwatch_composite_alarm")
		}
		if !awsHasMorePages(page.NextToken) {
			return nil
		}
		input.NextToken = page.NextToken
	}
}

func (g *CloudWatchGenerator) loadDashboards(svc *cloudwatch.Client) error {
	if !g.wantsCloudWatch("cloudwatch_dashboard") {
		return nil
	}
	seen := awsPageTokens{}
	input := &cloudwatch.ListDashboardsInput{}
	for {
		page, err := svc.ListDashboards(context.TODO(), input)
		if err != nil {
			return fmt.Errorf("list CloudWatch dashboards: %w", err)
		}
		if err := seen.check("ListDashboards", page.NextToken, false); err != nil {
			return err
		}
		for _, dashboard := range page.DashboardEntries {
			g.addCloudWatchResource(StringValue(dashboard.DashboardName), "aws_cloudwatch_dashboard")
		}
		if !awsHasMorePages(page.NextToken) {
			return nil
		}
		input.NextToken = page.NextToken
	}
}

func (g *CloudWatchGenerator) addCloudWatchResource(name, resourceType string) {
	if name != "" {
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(name, name, resourceType, "aws", cloudwatchAllowEmptyValues))
	}
}

// Auto Scaling creates, rewrites and deletes these alarms with their policy.
// The description is user-editable, so also require the policy as an action.
func targetTrackingAlarm(alarm types.MetricAlarm) bool {
	return strings.HasPrefix(StringValue(alarm.AlarmDescription), targetTrackingAlarmDescription) &&
		slices.ContainsFunc(alarm.AlarmActions, func(action string) bool {
			parts := strings.SplitN(action, ":", 7)
			return len(parts) == 7 && parts[2] == "autoscaling" && parts[5] == "scalingPolicy"
		})
}

func (g *CloudWatchGenerator) PostConvertHook() error {
	return g.convertAlarmResources()
}

// Refresh flattens unset numbers to zero. The provider rejects those zeros, or
// treats them as a conflicting alarm kind. A zero threshold is otherwise valid.
func omitUnsetAlarmFields(r terraformutils.Resource) {
	for _, field := range []string{"datapoints_to_alarm", "evaluation_interval", "evaluation_periods", "period"} {
		if r.Item[field] == "0" {
			delete(r.Item, field)
		}
	}
	if r.Item["threshold_metric_id"] != nil || r.Item["evaluation_criteria"] != nil {
		delete(r.Item, "threshold")
	}
}

// Dashboard labels such as ${MAX} are CloudWatch syntax, not Terraform templates.
func (g *CloudWatchGenerator) convertAlarmResources() error {
	for i, r := range g.Resources {
		if r.InstanceInfo.Type == "aws_cloudwatch_metric_alarm" {
			omitUnsetAlarmFields(r)
		}
		switch r.InstanceInfo.Type {
		case "aws_cloudwatch_metric_alarm", "aws_cloudwatch_composite_alarm", "aws_cloudwatch_dashboard":
			terraformutils.EscapeResourceLiterals(g.Resources[i : i+1])
		}
	}
	return nil
}
