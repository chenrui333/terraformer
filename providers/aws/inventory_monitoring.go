// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cloudwatchtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	kinesistypes "github.com/aws/aws-sdk-go-v2/service/kinesis/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_cloudwatch_metric_alarm", "cloudwatch:DescribeAlarms", inventoryAlarms)
	registerInventory("aws_cloudwatch_composite_alarm", "cloudwatch:DescribeAlarms", inventoryAlarms)
	registerInventory("aws_cloudtrail", "cloudtrail:DescribeTrails", inventoryTrails)
	registerInventory("aws_kinesis_stream", "kinesis:ListStreams", inventoryStreams)
	registerInventory("aws_sfn_state_machine", "states:ListStateMachines", inventoryStateMachines)
}

func inventoryAlarms(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := cloudwatch.NewFromConfig(cfg)
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	kind := cloudwatchtypes.AlarmTypeMetricAlarm
	if c.Type == "aws_cloudwatch_composite_alarm" {
		kind = cloudwatchtypes.AlarmTypeCompositeAlarm
	}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeAlarms(ctx, &cloudwatch.DescribeAlarmsInput{NextToken: token, AlarmTypes: []cloudwatchtypes.AlarmType{kind}})
		if err != nil {
			return nil, err
		}
		if kind == cloudwatchtypes.AlarmTypeCompositeAlarm {
			if p.CompositeAlarms == nil {
				return nil, errDataShape
			}
			for i := range p.CompositeAlarms {
				v := &p.CompositeAlarms[i]
				fields := map[string]string{}
				dataInt(fields, "suppressor_wait_period", v.ActionsSuppressorWaitPeriod, aws.ToString(v.ActionsSuppressor) == "")
				dataInt(fields, "suppressor_extension_period", v.ActionsSuppressorExtensionPeriod, aws.ToString(v.ActionsSuppressor) == "")
				if err := s.alarm(v.AlarmName, v.AlarmArn, v.ActionsEnabled, v.AlarmActions, v.OKActions, v.InsufficientDataActions, false, seen, fields); err != nil {
					return nil, err
				}
			}
			return p.NextToken, nil
		}
		if p.MetricAlarms == nil {
			return nil, errDataShape
		}
		for i := range p.MetricAlarms {
			v := &p.MetricAlarms[i]
			// An alarm on expressions has no metric of its own.
			expression := len(v.Metrics) != 0 || v.EvaluationCriteria != nil
			fields := map[string]string{"metric_query_count": strconv.Itoa(len(v.Metrics))}
			inventory.SetOptional(fields, "comparison_operator", string(v.ComparisonOperator), false)
			inventory.SetOptional(fields, "metric_name", aws.ToString(v.MetricName), expression)
			inventory.SetOptional(fields, "namespace", aws.ToString(v.Namespace), expression)
			inventory.SetOptional(fields, "statistic", string(v.Statistic), true)
			inventory.SetOptional(fields, "extended_statistic", aws.ToString(v.ExtendedStatistic), true)
			inventory.SetOptional(fields, "treat_missing_data", aws.ToString(v.TreatMissingData), true)
			inventory.SetOptional(fields, "unit", string(v.Unit), true)
			dataInt(fields, "evaluation_periods", v.EvaluationPeriods, false)
			dataInt(fields, "datapoints_to_alarm", v.DatapointsToAlarm, true)
			dataInt(fields, "period", v.Period, expression)
			// An anomaly detection band replaces the threshold.
			dataFloat(fields, "threshold", v.Threshold, aws.ToString(v.ThresholdMetricId) != "")
			if err := s.alarm(v.AlarmName, v.AlarmArn, v.ActionsEnabled, v.AlarmActions, v.OKActions, v.InsufficientDataActions, targetTrackingAlarm(*v), seen, fields); err != nil {
				return nil, err
			}
		}
		return p.NextToken, nil
	})
}

func (s dataScope) alarm(name, raw *string, enabled *bool, alarm, ok, insufficient []string, managed bool, seen computeSeen, fields map[string]string) error {
	id := aws.ToString(name)
	if !computeID(s.c.Type, id) || !seen.first(id) {
		return errDataShape
	}
	dataBool(fields, "actions_enabled", enabled)
	fields["alarm_action_count"] = strconv.Itoa(len(alarm))
	fields["ok_action_count"] = strconv.Itoa(len(ok))
	fields["insufficient_data_action_count"] = strconv.Itoa(len(insufficient))
	r := s.observe(id, raw, "cloudwatch", "alarm:"+id, true, fields)
	// Target tracking policies create, change and delete these alarms.
	if managed {
		dataServiceOwned(r)
	}
	for relation, actions := range map[string][]string{"alarm-action": alarm, "ok-action": ok, "insufficient-data-action": insufficient} {
		for _, action := range actions {
			target, err := arn.Parse(action)
			if err != nil || target.Service != "sns" || r.Ownership == "external" || !computeID("aws_sns_topic", action) {
				continue
			}
			r.Links = append(r.Links, inventory.Link{Relation: relation, Type: "aws_sns_topic", ID: action, Account: target.AccountID, Region: target.Region})
		}
	}
	return nil
}

func inventoryTrails(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	// Without shadow trails, each trail appears only in its home region.
	p, err := (*cloudtrailSDKReader)(cloudtrail.NewFromConfig(cfg)).DescribeTrails(ctx, &cloudtrail.DescribeTrailsInput{IncludeShadowTrails: aws.Bool(false)})
	if err != nil {
		return err
	}
	if p.TrailList == nil {
		return errDataShape
	}
	seen := computeSeen{}
	for i := range p.TrailList {
		v := &p.TrailList[i]
		id := aws.ToString(v.TrailARN)
		ref, err := arn.Parse(id)
		if err != nil || !computeID(c.Type, id) || !seen.first(id) || ref.Partition != inventory.AWSPartition(cfg.Region) || ref.Region != cfg.Region || ref.Resource != "trail/"+aws.ToString(v.Name) {
			return errDataShape
		}
		fields := map[string]string{"cloudwatch_logs_configured": strconv.FormatBool(aws.ToString(v.CloudWatchLogsLogGroupArn) != "")}
		dataBool(fields, "is_multi_region_trail", v.IsMultiRegionTrail)
		dataBool(fields, "is_organization_trail", v.IsOrganizationTrail)
		dataBool(fields, "include_global_service_events", v.IncludeGlobalServiceEvents)
		dataBool(fields, "enable_log_file_validation", v.LogFileValidationEnabled)
		// A member account also sees the trail of its organization.
		r := addObservation(c, account, id, aws.ToString(v.Name), ref.AccountID, false, fields)
		if r != nil && r.Ownership != "external" {
			dataKey(r, "encryption-key", v.KmsKeyId)
			dataRole(r, v.CloudWatchLogsRoleArn)
		}
	}
	return nil
}

func inventoryStreams(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*kinesisSDKReader)(kinesis.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListStreams(ctx, &kinesis.ListStreamsInput{ExclusiveStartStreamName: token})
		if err != nil {
			return nil, err
		}
		if p.StreamNames == nil || p.HasMoreStreams == nil {
			return nil, errDataShape
		}
		for _, name := range p.StreamNames {
			out, err := client.DescribeStreamSummary(ctx, &kinesis.DescribeStreamSummaryInput{StreamName: &name})
			if err != nil {
				c.Status = inventory.Incomplete
				return nil, err
			}
			v := out.StreamDescriptionSummary
			if v == nil {
				return nil, errDataShape
			}
			id := aws.ToString(v.StreamARN)
			if !computeID(c.Type, id) || !seen.first(id) || computeARN(id, "kinesis", cfg.Region, account) != "stream/"+name {
				return nil, errDataShape
			}
			fields := map[string]string{}
			inventory.SetOptional(fields, "encryption_type", string(v.EncryptionType), false)
			dataInt(fields, "retention_period", v.RetentionPeriodHours, false)
			dataInt(fields, "max_record_size_in_kib", v.MaxRecordSizeInKiB, false)
			if v.StreamModeDetails != nil {
				inventory.SetOptional(fields, "stream_mode", string(v.StreamModeDetails.StreamMode), false)
				// Kinesis changes the shards of an on-demand stream.
				if v.StreamModeDetails.StreamMode == kinesistypes.StreamModeOnDemand {
					fields["shard_count"] = inventory.NotSet
				} else {
					dataInt(fields, "shard_count", v.OpenShardCount, false)
				}
			}
			r := addObservation(c, account, id, name, account, false, fields)
			networkNotReady(r, v.StreamStatus == kinesistypes.StreamStatusActive || v.StreamStatus == kinesistypes.StreamStatusUpdating)
			dataKey(r, "encryption-key", v.KeyId)
		}
		if !*p.HasMoreStreams {
			return nil, nil
		}
		if len(p.StreamNames) == 0 {
			return nil, errDataShape
		}
		return &p.StreamNames[len(p.StreamNames)-1], nil
	})
}

func inventoryStateMachines(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*sfnSDKReader)(sfn.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListStateMachines(ctx, &sfn.ListStateMachinesInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.StateMachines == nil {
			return nil, errDataShape
		}
		for _, v := range p.StateMachines {
			id, name := aws.ToString(v.StateMachineArn), aws.ToString(v.Name)
			if !computeID(c.Type, id) || !seen.first(id) || computeARN(id, "states", cfg.Region, account) != "stateMachine:"+name {
				return nil, errDataShape
			}
			fields := map[string]string{}
			inventory.SetOptional(fields, "type", string(v.Type), false)
			addObservation(c, account, id, name, account, false, fields)
		}
		return p.NextToken, nil
	})
}
