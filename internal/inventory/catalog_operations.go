// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	const (
		name = `[A-Za-z0-9_.-]{1,64}`
		uuid = `[0-9A-Fa-f]{8}(?:-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}`
	)
	Register("aws_cloudwatch_event_archive", Capability{Service: "cloudwatch", StateID: lazyregexp.New(`^[A-Za-z0-9_.-]{1,48}$`), Fields: []string{"state", "retention_days"}})
	Register("aws_scheduler_schedule_group", Capability{Service: "scheduler", StateID: lazyregexp.New(`^` + name + `$`), Fields: []string{"state"}})
	Register("aws_scheduler_schedule", Capability{Service: "scheduler", StateID: lazyregexp.New(`^` + name + `/` + name + `$`), Fields: []string{"state", "target_service"}})

	// AWS services and Organizations add a prefix to the plans they manage.
	Register("aws_backup_plan", Capability{Service: "backup", StateID: lazyregexp.New(`^(?:[a-z]+/)*` + uuid + `$`), Fields: []string{"rule_count", "copy_action_count", "continuous_backup_rule_count", "delete_after_days", "cold_storage_after_days"}})
	// AWS documents no format for selection IDs, so allow the same prefix.
	Register("aws_backup_selection", Capability{Service: "backup", StateID: lazyregexp.New(`^(?:[a-z]+/)*` + uuid + `$`), Fields: []string{"resource_count", "excluded_resource_count", "tag_condition_count", "all_resources"}})
	Register("aws_backup_vault_lock_configuration", Capability{Service: "backup", StateID: lazyregexp.New(`^[A-Za-z0-9_-]{2,50}$`), Fields: []string{"min_retention_days", "max_retention_days", "compliance_mode"}})

	// State records only the resource ID of a target and only the name of a
	// policy. The dimension separates a resource ID from a policy name.
	const target = `[a-z0-9-]+/[^[:cntrl:]]+/[a-zA-Z0-9-]+:[A-Za-z0-9-]+:[A-Za-z0-9]+`
	Register("aws_appautoscaling_target", Capability{Service: "appautoscaling", StateID: lazyregexp.New(`^` + target + `$`),
		Fields: []string{"min_capacity", "max_capacity", "dynamic_scaling_in_suspended", "dynamic_scaling_out_suspended", "scheduled_scaling_suspended"}})
	Register("aws_appautoscaling_policy", Capability{Service: "appautoscaling", StateID: lazyregexp.New(`^` + target + `/[^[:cntrl:]]{1,256}$`),
		Fields: []string{"policy_type", "target_value", "disable_scale_in", "scale_in_cooldown", "scale_out_cooldown", "adjustment_type", "metric_aggregation_type"}})
}
