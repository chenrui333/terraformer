// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	planID       = "11111111-2222-4333-8444-555555555555"
	planARN      = "arn:aws:backup:us-east-1:123456789012:backup-plan:"
	selectionID  = "99999999-2222-4333-8444-555555555555"
	scheduleARN  = "arn:aws:scheduler:us-east-1:123456789012:"
	scheduleSQS  = "arn:aws:sqs:us-east-1:123456789012:jobs"
	scalingARN   = "arn:aws:application-autoscaling:us-east-1:123456789012:scalable-target/0a1b"
	scalingECS   = "service/platform/web"
	scalingCount = "ecs:service:DesiredCount"
)

// operationsScan answers by path, or by operation for AWS JSON services.
func operationsScan(t *testing.T, kind string, responses map[string]string) inventory.Collection {
	t.Helper()
	return dataScan(t, kind, func(r *http.Request) (*http.Response, error) { return inventoryResponse(t, responses, r) })
}

func TestInventoryEventArchives(t *testing.T) {
	archive := func(name, bus, rest string) string {
		return `{"ArchiveName":"` + name + `","EventSourceArn":"arn:aws:events:us-east-1:` + bus + `","StateReason":"private-response"` + rest + `}`
	}
	scan := func(rows ...string) inventory.Collection {
		return operationsScan(t, "aws_cloudwatch_event_archive", map[string]string{"ListArchives": `{"Archives":[` + strings.Join(rows, ",") + `]}`})
	}
	checkFieldRows(t, "aws_cloudwatch_event_archive", []fieldRow{
		{`,"State":"ENABLED","RetentionDays":30`, map[string]string{"state": "ENABLED", "retention_days": "30"}},
		{`,"State":"DISABLED","RetentionDays":0`, map[string]string{"state": "DISABLED", "retention_days": inventory.NotSet}},
		{``, map[string]string{"state": "", "retention_days": inventory.NotSet}},
	}, func(body string) inventory.Collection {
		return scan(archive("orders", "123456789012:event-bus/orders", body))
	})
	c := scan(archive("orders", "123456789012:event-bus/orders", `,"State":"ENABLED"`), archive("late", "123456789012:event-bus/default", `,"State":"CREATING"`))
	if c.Status != inventory.Complete || len(c.Resources) != 2 || c.Resources[0].Ownership != "unknown" || c.Resources[1].Ownership != "account" ||
		!slices.Equal(c.Resources[1].Links, []inventory.Link{{Relation: "event-bus", Type: "aws_cloudwatch_event_bus", ID: "orders"}}) {
		t.Error(c)
	}
	c = scan(archive("orders", "222222222222:event-bus/orders", ""), archive("ok", "123456789012:event-bus/default", ""), archive("ok", "123456789012:event-bus/default", ""))
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 {
		t.Error(c)
	}
}

func TestInventorySchedules(t *testing.T) {
	schedule := func(group, name, target, rest string) string {
		return `{"Arn":"` + scheduleARN + `schedule/` + group + `/` + name + `","GroupName":"` + group + `","Name":"` + name + `","Target":{"Arn":"` + target + `"}` + rest + `}`
	}
	scan := func(rows ...string) inventory.Collection {
		// Any other path is fatal: a single schedule includes its input.
		return operationsScan(t, "aws_scheduler_schedule", map[string]string{"/schedules": `{"Schedules":[` + strings.Join(rows, ",") + `]}`})
	}
	checkFieldRows(t, "aws_scheduler_schedule", []fieldRow{
		{scheduleSQS + `|,"State":"ENABLED"`, map[string]string{"state": "ENABLED", "target_service": "sqs"}},
		{`arn:aws:scheduler:::aws-sdk:s3:putObject|,"State":"DISABLED"`, map[string]string{"state": "DISABLED", "target_service": "aws-sdk:s3"}},
		{`arn:aws:states:us-east-1:123456789012:stateMachine:private-response|`, map[string]string{"state": "", "target_service": "states"}},
	}, func(body string) inventory.Collection {
		target, rest, _ := strings.Cut(body, "|")
		return scan(schedule("jobs", "nightly", target, rest))
	})
	const topic, function = "arn:aws:sns:us-east-1:222222222222:ops", "arn:aws:lambda:us-east-1:123456789012:function:worker:live"
	c := scan(schedule("jobs", "a", scheduleSQS, ""), schedule("jobs", "b", topic, ""), schedule("default", "b", function, ""))
	if c.Status != inventory.Complete || len(c.Resources) != 3 {
		t.Fatal(c)
	}
	for id, link := range map[string]inventory.Link{
		"jobs/a":    {Relation: "target", Type: "aws_sqs_queue", ID: scheduleSQS, Account: "123456789012", Region: "us-east-1"},
		"jobs/b":    {Relation: "target", Type: "aws_sns_topic", ID: topic, Account: "222222222222", Region: "us-east-1"},
		"default/b": {Relation: "target", Type: "aws_lambda_function", ID: "worker", Account: "123456789012", Region: "us-east-1"},
	} {
		group, _, _ := strings.Cut(id, "/")
		if r := groupRow(t, c, id); r.Ownership != "account" || !slices.Contains(r.Links, link) || !slices.Contains(r.Links, inventory.Link{Relation: "group", Type: "aws_scheduler_schedule_group", ID: group}) {
			t.Errorf("%s: %+v", id, r)
		}
	}
	for _, bad := range []string{
		schedule("jobs", "a", "private-response", ""),
		schedule("jobs", "a", strings.Replace(topic, "ops", "private response", 1), ""),
		strings.Replace(schedule("jobs", "a", scheduleSQS, ""), "123456789012:schedule/", "222222222222:schedule/", 1),
	} {
		if c := scan(bad, schedule("jobs", "ok", scheduleSQS, "")); c.Status != inventory.Incomplete || !slices.ContainsFunc(c.Resources, func(r inventory.Resource) bool { return r.ID == "jobs/ok" }) {
			t.Error(c)
		}
	}

	group := func(name, state string) string {
		return `{"Arn":"` + scheduleARN + `schedule-group/` + name + `","Name":"` + name + `","State":"` + state + `"}`
	}
	groups := func(rows ...string) inventory.Collection {
		return operationsScan(t, "aws_scheduler_schedule_group", map[string]string{"/schedule-groups": `{"ScheduleGroups":[` + strings.Join(rows, ",") + `]}`})
	}
	checkFieldRows(t, "aws_scheduler_schedule_group", []fieldRow{
		{"ACTIVE", map[string]string{"state": "ACTIVE"}}, {"DELETING", map[string]string{"state": "DELETING"}}, {"", map[string]string{"state": ""}},
	}, func(state string) inventory.Collection { return groups(group("jobs", state)) })
	c = groups(group("default", "ACTIVE"), group("jobs", "ACTIVE"), group("old", "DELETING"))
	for id, want := range map[string]string{"default": "external", "jobs": "account", "old": "unknown"} {
		if r := groupRow(t, c, id); r.Ownership != want {
			t.Errorf("%s: %+v", id, r)
		}
	}
}

func TestInventoryBackupPlans(t *testing.T) {
	const none = inventory.NotSet
	list := func(ids ...string) string {
		rows := make([]string, len(ids))
		for i, id := range ids {
			rows[i] = `{"BackupPlanId":"` + id + `","BackupPlanArn":"` + planARN + id + `","BackupPlanName":"nightly"}`
		}
		return `{"BackupPlansList":[` + strings.Join(rows, ",") + `]}`
	}
	detail := func(id, rules string) string {
		return `{"BackupPlanId":"` + id + `","BackupPlan":{"BackupPlanName":"nightly","Rules":[` + rules + `]}}`
	}
	scan := func(rules string) inventory.Collection {
		return operationsScan(t, "aws_backup_plan", map[string]string{"/backup/plans": list(planID), "/backup/plans/" + planID: detail(planID, rules)})
	}
	const vault = `"RuleName":"private-response","TargetBackupVaultName":"main"`
	checkFieldRows(t, "aws_backup_plan", []fieldRow{
		{`{` + vault + `,"EnableContinuousBackup":true,"Lifecycle":{"DeleteAfterDays":35,"MoveToColdStorageAfterDays":7},"CopyActions":[{"DestinationBackupVaultArn":"private-response"}]},{` + vault + `,"Lifecycle":{"DeleteAfterDays":365}},{` + vault + `,"Lifecycle":{"DeleteAfterDays":35}}`,
			map[string]string{"rule_count": "3", "copy_action_count": "1", "continuous_backup_rule_count": "1", "delete_after_days": "35,365", "cold_storage_after_days": "7"}},
		{`{` + vault + `}`, map[string]string{"rule_count": "1", "copy_action_count": "0", "continuous_backup_rule_count": "0", "delete_after_days": none, "cold_storage_after_days": none}},
	}, scan)
	if c := scan(`{` + vault + `}`); c.Resources[0].Ownership != "account" || c.Resources[0].Name != "nightly" || !slices.Equal(c.Resources[0].Links, []inventory.Link{{Relation: "vault", Type: "aws_backup_vault", ID: "main"}}) {
		t.Error(c)
	}

	// EFS and Organizations own the plans that have a prefix. A denied or
	// deleted plan hides no other.
	const other, automatic = "aaaaaaaa-2222-4333-8444-555555555555", "aws/efs/bbbbbbbb-2222-4333-8444-555555555555"
	for mode, want := range map[string]int{"denied": 3, "deleted": 2} {
		c := dataScan(t, "aws_backup_plan", func(r *http.Request) (*http.Response, error) {
			switch {
			case r.URL.Path == "/backup/plans" || r.URL.Path == "/backup/plans/":
				return sqsDiscoveryResponse(200, list(planID, automatic, other))
			case !strings.Contains(r.URL.Path, planID):
				id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/backup/plans/"), "/")
				return sqsDiscoveryResponse(200, detail(id, `{`+vault+`}`))
			case mode == "denied":
				return sqsDiscoveryResponse(403, resolverDeny)
			}
			resp, err := sqsDiscoveryResponse(400, `{}`)
			resp.Header.Set("X-Amzn-ErrorType", "ResourceNotFoundException")
			return resp, err
		})
		if c.Status != inventory.Incomplete || len(c.Resources) != want || groupRow(t, c, automatic).Ownership != "external" || groupRow(t, c, other).Config["rule_count"] != "1" {
			t.Errorf("%s: %+v", mode, c)
		}
	}
	foreign := strings.Replace(list(planID), "123456789012", "222222222222", 1)
	if c := operationsScan(t, "aws_backup_plan", map[string]string{"/backup/plans": foreign}); c.Status != inventory.Incomplete || len(c.Resources) != 0 {
		t.Error(c)
	}
}

func TestInventoryBackupSelections(t *testing.T) {
	const plans = `{"BackupPlansList":[{"BackupPlanId":"` + planID + `","BackupPlanArn":"` + planARN + planID + `"}]}`
	const role = "arn:aws:iam::123456789012:role/backup"
	path := "/backup/plans/" + planID + "/selections"
	scan := func(detail string) inventory.Collection {
		return operationsScan(t, "aws_backup_selection", map[string]string{
			"/backup/plans":          plans,
			path:                     `{"BackupSelectionsList":[{"BackupPlanId":"` + planID + `","SelectionId":"` + selectionID + `","SelectionName":"tagged","IamRoleArn":"` + role + `"}]}`,
			path + "/" + selectionID: `{"SelectionId":"` + selectionID + `","BackupSelection":{` + detail + `}}`,
		})
	}
	checkFieldRows(t, "aws_backup_selection", []fieldRow{
		{`"Resources":["*"],"NotResources":["arn:aws:rds:private-response"],"ListOfTags":[{"ConditionKey":"backup","ConditionValue":"private-response"}],"Conditions":{"StringNotLike":[{"ConditionKey":"private-response"}]}`,
			map[string]string{"resource_count": "1", "excluded_resource_count": "1", "tag_condition_count": "2", "all_resources": "true"}},
		{`"Resources":[]`, map[string]string{"resource_count": "0", "excluded_resource_count": "0", "tag_condition_count": "0", "all_resources": "false"}},
	}, scan)
	c := scan(`"Resources":["*"]`)
	if r := c.Resources[0]; r.ID != selectionID || r.Ownership != "account" || !slices.Equal(r.Links, []inventory.Link{
		{Relation: "plan", Type: "aws_backup_plan", ID: planID}, {Relation: "role", Type: "aws_iam_role", ID: "backup", Region: "global", Account: "123456789012"}}) {
		t.Error(r)
	}
	for detail, want := range map[string]int{"list": 0, "selection": 1} {
		c := dataScan(t, "aws_backup_selection", func(r *http.Request) (*http.Response, error) {
			switch p := strings.TrimSuffix(r.URL.Path, "/"); {
			case p == "/backup/plans":
				return sqsDiscoveryResponse(200, plans)
			case p == path && detail != "list":
				return sqsDiscoveryResponse(200, `{"BackupSelectionsList":[{"BackupPlanId":"`+planID+`","SelectionId":"`+selectionID+`","IamRoleArn":"`+role+`"}]}`)
			}
			return sqsDiscoveryResponse(403, resolverDeny)
		})
		if c.Status != inventory.Incomplete || len(c.Resources) != want {
			t.Errorf("%s: %+v", detail, c)
		}
	}
}

// AWS documents no format for selection IDs. Accept the prefix that the ID of
// the plan has, so that a managed plan does not leave the scan incomplete.
func TestInventoryManagedBackupSelections(t *testing.T) {
	const plan = "aws/efs/" + planID
	for _, id := range []string{selectionID, "aws/efs/" + selectionID} {
		c := dataScan(t, "aws_backup_selection", func(r *http.Request) (*http.Response, error) {
			switch strings.TrimSuffix(r.URL.Path, "/") {
			case "/backup/plans":
				return sqsDiscoveryResponse(200, `{"BackupPlansList":[{"BackupPlanId":"`+plan+`","BackupPlanArn":"`+planARN+plan+`"}]}`)
			case "/backup/plans/" + plan + "/selections":
				return sqsDiscoveryResponse(200, `{"BackupSelectionsList":[{"BackupPlanId":"`+plan+`","SelectionId":"`+id+`","IamRoleArn":"arn:aws:iam::123456789012:role/backup"}]}`)
			}
			return sqsDiscoveryResponse(200, `{"BackupSelection":{"Resources":[]}}`)
		})
		if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != id || c.Resources[0].Ownership != "external" {
			t.Errorf("%s: %+v", id, c)
		}
	}
}

func TestInventoryVaultLocks(t *testing.T) {
	vault := func(name, rest string) string {
		return `{"BackupVaultName":"` + name + `","BackupVaultArn":"arn:aws:backup:us-east-1:123456789012:backup-vault:` + name + `","VaultType":"BACKUP_VAULT"` + rest + `}`
	}
	scan := func(rows ...string) inventory.Collection {
		return operationsScan(t, "aws_backup_vault_lock_configuration", map[string]string{"/backup-vaults": `{"BackupVaultList":[` + strings.Join(rows, ",") + `]}`})
	}
	checkFieldRows(t, "aws_backup_vault_lock_configuration", []fieldRow{
		{`,"Locked":true,"MinRetentionDays":7,"MaxRetentionDays":365,"LockDate":1700000000`, map[string]string{"min_retention_days": "7", "max_retention_days": "365", "compliance_mode": "true"}},
		{`,"Locked":true`, map[string]string{"min_retention_days": inventory.NotSet, "max_retention_days": inventory.NotSet, "compliance_mode": "false"}},
	}, func(rest string) inventory.Collection { return scan(vault("main", rest)) })
	c := scan(vault("open", `,"Locked":false`), vault("aws/efs/automatic", `,"Locked":true`), vault("main", `,"Locked":true`))
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != "main" || c.Resources[0].Ownership != "account" {
		t.Error(c)
	}
}

func scalingScan(t *testing.T, kind string, rows map[string]string) inventory.Collection {
	t.Helper()
	list := map[string]string{"aws_appautoscaling_target": "ScalableTargets", "aws_appautoscaling_policy": "ScalingPolicies"}[kind]
	return dataScan(t, kind, func(r *http.Request) (*http.Response, error) {
		var in struct{ ServiceNamespace string }
		data, err := io.ReadAll(r.Body)
		if err != nil || json.Unmarshal(data, &in) != nil || in.ServiceNamespace == "" {
			t.Fatal("read without a namespace")
		}
		body := rows[in.ServiceNamespace]
		if body == "denied" {
			return sqsDiscoveryResponse(400, resolverDeny)
		}
		return sqsDiscoveryResponse(200, `{"`+list+`":[`+body+`]}`)
	})
}

func TestInventoryScalableTargets(t *testing.T) {
	const kind = "aws_appautoscaling_target"
	target := func(namespace, resource, dimension, rest string) string {
		return `{"ServiceNamespace":"` + namespace + `","ResourceId":"` + resource + `","ScalableDimension":"` + dimension + `","ScalableTargetARN":"` + scalingARN + `"` + rest + `}`
	}
	checkFieldRows(t, kind, []fieldRow{
		{`,"MinCapacity":1,"MaxCapacity":4,"SuspendedState":{"DynamicScalingInSuspended":true,"DynamicScalingOutSuspended":true,"ScheduledScalingSuspended":true}`,
			map[string]string{"min_capacity": "1", "max_capacity": "4", "dynamic_scaling_in_suspended": "true", "dynamic_scaling_out_suspended": "true", "scheduled_scaling_suspended": "true"}},
		{`,"MinCapacity":0,"MaxCapacity":8,"SuspendedState":{"DynamicScalingInSuspended":false,"DynamicScalingOutSuspended":false,"ScheduledScalingSuspended":false}`,
			map[string]string{"min_capacity": "0", "max_capacity": "8", "dynamic_scaling_in_suspended": "false", "dynamic_scaling_out_suspended": "false", "scheduled_scaling_suspended": "false"}},
		{"", map[string]string{"min_capacity": "", "max_capacity": "", "dynamic_scaling_in_suspended": ""}},
	}, func(rest string) inventory.Collection {
		return scalingScan(t, kind, map[string]string{"ecs": target("ecs", scalingECS, scalingCount, rest)})
	})
	// A table's read and write targets share a resource ID.
	rows := map[string]string{
		"ecs":         target("ecs", scalingECS, scalingCount, ""),
		"dynamodb":    target("dynamodb", "table/events/index/by-day", "dynamodb:index:ReadCapacityUnits", "") + "," + target("dynamodb", "table/events", "dynamodb:table:ReadCapacityUnits", "") + "," + target("dynamodb", "table/events", "dynamodb:table:WriteCapacityUnits", ""),
		"rds":         target("rds", "cluster:orders", "rds:cluster:ReadReplicaCount", ""),
		"elasticache": target("elasticache", "replication-group/cart", "elasticache:replication-group:Replicas", ""),
		"sagemaker":   target("sagemaker", "endpoint/a/variant/b", "sagemaker:variant:DesiredInstanceCount", ""),
	}
	c := scalingScan(t, kind, rows)
	if c.Status != inventory.Complete || len(c.Resources) != 7 {
		t.Fatal(c)
	}
	for id, link := range map[string]inventory.Link{
		"ecs/" + scalingECS + "/" + scalingCount:                                    {Type: "aws_ecs_service", ID: "arn:aws:ecs:us-east-1:123456789012:" + scalingECS},
		"dynamodb/table/events/index/by-day/dynamodb:index:ReadCapacityUnits":       {Type: "aws_dynamodb_table", ID: "events"},
		"dynamodb/table/events/dynamodb:table:WriteCapacityUnits":                   {Type: "aws_dynamodb_table", ID: "events"},
		"rds/cluster:orders/rds:cluster:ReadReplicaCount":                           {Type: "aws_rds_cluster", ID: "orders"},
		"elasticache/replication-group/cart/elasticache:replication-group:Replicas": {Type: "aws_elasticache_replication_group", ID: "cart"},
	} {
		link.Relation = "scales"
		if r := groupRow(t, c, id); r.Ownership != "account" || !slices.Equal(r.Links, []inventory.Link{link}) {
			t.Errorf("%s: %+v", id, r)
		}
	}
	for mode, want := range map[string]struct {
		rows      map[string]string
		status    string
		resources int
	}{
		"later namespace denied": {map[string]string{"ecs": rows["ecs"], "workspaces": "denied"}, inventory.Incomplete, 1},
		"other namespace":        {map[string]string{"rds": rows["ecs"]}, inventory.Incomplete, 0},
		"repeated":               {map[string]string{"ecs": rows["ecs"] + "," + rows["ecs"]}, inventory.Incomplete, 1},
		"foreign":                {map[string]string{"ecs": strings.Replace(rows["ecs"], "123456789012", "222222222222", 1)}, inventory.Incomplete, 0},
	} {
		if c := scalingScan(t, kind, want.rows); c.Status != want.status || len(c.Resources) != want.resources || c.Permission != "" {
			t.Errorf("%s: %+v", mode, c)
		}
	}
	all := dataScan(t, kind, func(*http.Request) (*http.Response, error) { return sqsDiscoveryResponse(400, resolverDeny) })
	if all.Status != inventory.Denied || all.Permission != "application-autoscaling:DescribeScalableTargets" {
		t.Error(all)
	}
}

func TestInventoryScalingPolicies(t *testing.T) {
	const kind, none = "aws_appautoscaling_policy", inventory.NotSet
	policy := func(name, rest string) string {
		return `{"ServiceNamespace":"ecs","ResourceId":"` + scalingECS + `","ScalableDimension":"` + scalingCount + `","PolicyName":"` + name + `","PolicyARN":"arn:aws:autoscaling:us-east-1:123456789012:scalingPolicy:0a1b:resource/ecs/` + scalingECS + `:policyName/` + name + `"` + rest + `}`
	}
	scan := func(rows ...string) inventory.Collection {
		return scalingScan(t, kind, map[string]string{"ecs": strings.Join(rows, ",")})
	}
	checkFieldRows(t, kind, []fieldRow{
		{`,"PolicyType":"TargetTrackingScaling","TargetTrackingScalingPolicyConfiguration":{"TargetValue":12.5,"DisableScaleIn":false,"ScaleInCooldown":60,"ScaleOutCooldown":30,"CustomizedMetricSpecification":{"MetricName":"private-response"}}`,
			map[string]string{"policy_type": "TargetTrackingScaling", "target_value": "12.5", "disable_scale_in": "false", "scale_in_cooldown": "60", "scale_out_cooldown": "30", "adjustment_type": none, "metric_aggregation_type": none}},
		{`,"PolicyType":"StepScaling","StepScalingPolicyConfiguration":{"AdjustmentType":"ChangeInCapacity","MetricAggregationType":"Maximum"}`,
			map[string]string{"policy_type": "StepScaling", "target_value": none, "disable_scale_in": none, "scale_in_cooldown": none, "scale_out_cooldown": none, "adjustment_type": "ChangeInCapacity", "metric_aggregation_type": "Maximum"}},
		{`,"PolicyType":"TargetTrackingScaling","TargetTrackingScalingPolicyConfiguration":{}`, map[string]string{"target_value": "", "disable_scale_in": "", "scale_in_cooldown": none}},
		{"", map[string]string{"policy_type": "", "target_value": "", "disable_scale_in": "", "scale_in_cooldown": "", "adjustment_type": ""}},
	}, func(rest string) inventory.Collection { return scan(policy("cpu", rest)) })
	c := scan(policy("team/burst", ""), policy("cpu", ""))
	parent := "ecs/" + scalingECS + "/" + scalingCount
	if c.Status != inventory.Complete || len(c.Resources) != 2 || !slices.Equal(groupRow(t, c, parent+"/team/burst").Links, []inventory.Link{{Relation: "target", Type: "aws_appautoscaling_target", ID: parent}}) {
		t.Error(c)
	}
	if c := scan(strings.Replace(policy("cpu", ""), ":policyName/cpu", ":policyName/other", 1)); c.Status != inventory.Incomplete || len(c.Resources) != 0 {
		t.Error(c)
	}
}

func TestInventoryOperationsPages(t *testing.T) {
	for kind, l := range map[string]struct{ path, list, permission string }{
		"aws_cloudwatch_event_archive":        {"ListArchives", "Archives", "events:ListArchives"},
		"aws_scheduler_schedule_group":        {"/schedule-groups", "ScheduleGroups", "scheduler:ListScheduleGroups"},
		"aws_scheduler_schedule":              {"/schedules", "Schedules", "scheduler:ListSchedules"},
		"aws_backup_plan":                     {"/backup/plans", "BackupPlansList", "backup:ListBackupPlans"},
		"aws_backup_selection":                {"/backup/plans", "BackupPlansList", "backup:ListBackupPlans"},
		"aws_backup_vault_lock_configuration": {"/backup-vaults", "BackupVaultList", "backup:ListBackupVaults"},
	} {
		for mode, want := range map[string]string{"denied": inventory.Denied, "later-denied": inventory.Incomplete, "malformed": inventory.Incomplete, "repeated": inventory.Incomplete, "empty": inventory.Complete} {
			calls := 0
			c := dataScan(t, kind, func(r *http.Request) (*http.Response, error) {
				calls++
				if op := arnLastSegment(r.Header.Get("X-Amz-Target"), "."); op != l.path && strings.TrimSuffix(r.URL.Path, "/") != l.path || calls > 2 {
					t.Fatal("unexpected read", r.URL)
				}
				switch {
				case mode == "denied" || mode == "later-denied" && calls == 2:
					return sqsDiscoveryResponse(400, resolverDeny)
				case mode == "malformed":
					return sqsDiscoveryResponse(200, `{}`)
				case mode == "empty":
					return sqsDiscoveryResponse(200, `{"`+l.list+`":[]}`)
				}
				return sqsDiscoveryResponse(200, `{"`+l.list+`":[],"NextToken":"next"}`)
			})
			if c.Status != want || len(c.Resources) != 0 || mode == "denied" && c.Permission != l.permission {
				t.Errorf("%s/%s: %+v", kind, mode, c)
			}
		}
	}
}
