// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"reflect"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestTargetTrackingAlarm(t *testing.T) {
	const (
		owned  = targetTrackingAlarmDescription + " arn:aws:autoscaling:us-east-1:123456789012:scalingPolicy:id."
		policy = "arn:aws:autoscaling:us-east-1:123456789012:scalingPolicy:id:autoScalingGroupName/web:policyName/cpu"
		topic  = "arn:aws:sns:us-east-1:123456789012:oncall"
	)
	for name, tt := range map[string]struct {
		description, action string
		want                bool
	}{
		"managed by a policy":        {owned, policy, true},
		"copied text only":           {owned, topic, false},
		"user alarm runs the policy": {"Scale out early", policy, false},
	} {
		alarm := types.MetricAlarm{AlarmDescription: aws.String(tt.description), AlarmActions: []string{topic, tt.action}}
		if got := targetTrackingAlarm(alarm); got != tt.want {
			t.Errorf("%s: targetTrackingAlarm() = %t, want %t", name, got, tt.want)
		}
	}
}

func TestCloudWatchDashboardLabelsAreLiterals(t *testing.T) {
	g := &CloudWatchGenerator{}
	g.addCloudWatchResource("ops", "aws_cloudwatch_dashboard")
	g.Resources[0].Item = map[string]any{"dashboard_body": `{"label":"${MAX}"}`}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if got := g.Resources[0].Item["dashboard_body"]; got != `{"label":"$${MAX}"}` {
		t.Fatalf("dashboard_body = %q", got)
	}
}

func TestMetricAlarmOmitsUnsetNumbers(t *testing.T) {
	g := &CloudWatchGenerator{}
	for name, item := range map[string]map[string]any{
		"static":  {"threshold": "0", "period": "60", "evaluation_periods": "1", "evaluation_interval": "0", "datapoints_to_alarm": "0"},
		"anomaly": {"threshold": "0", "threshold_metric_id": "ad1", "evaluation_periods": "2", "period": "0"},
		"promql":  {"threshold": "0", "evaluation_criteria": []any{}, "evaluation_periods": "0", "evaluation_interval": "60"},
	} {
		g.addCloudWatchResource(name, "aws_cloudwatch_metric_alarm")
		g.Resources[len(g.Resources)-1].Item = item
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]any{
		"static":  {"threshold": "0", "period": "60", "evaluation_periods": "1"},
		"anomaly": {"threshold_metric_id": "ad1", "evaluation_periods": "2"},
		"promql":  {"evaluation_criteria": []any{}, "evaluation_interval": "60"},
	}
	for _, r := range g.Resources {
		if name := r.InstanceState.ID; !reflect.DeepEqual(r.Item, want[name]) {
			t.Errorf("%s = %v, want %v", name, r.Item, want[name])
		}
	}
}

func TestSelectsAWSResource(t *testing.T) {
	family := []string{"cloudwatch_metric_alarm", "cloudwatch_dashboard"}
	for name, tt := range map[string]struct {
		services []string
		want     bool
	}{
		"no filter":           {nil, true},
		"untyped filter":      {[]string{""}, true},
		"same type":           {[]string{"cloudwatch_dashboard"}, true},
		"sibling type":        {[]string{"cloudwatch_metric_alarm"}, false},
		"other service":       {[]string{"vpc"}, true},
		"sibling and untyped": {[]string{"cloudwatch_metric_alarm", ""}, true},
	} {
		var filters []terraformutils.ResourceFilter
		for _, service := range tt.services {
			filters = append(filters, terraformutils.ResourceFilter{ServiceName: service})
		}
		if got := selectsAWSResource(filters, family, "cloudwatch_dashboard"); got != tt.want {
			t.Errorf("%s: selectsAWSResource() = %t, want %t", name, got, tt.want)
		}
	}
}
