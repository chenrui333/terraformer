// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const (
		name = `[A-Za-z0-9_.-]{1,64}`
		uuid = `[0-9A-Fa-f]{8}(?:-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}`
	)
	register("aws_cloudwatch_event_archive", "cloudwatch", `^[A-Za-z0-9_.-]{1,48}$`, "state retention_days", 0)
	register("aws_scheduler_schedule_group", "scheduler", `^`+name+`$`, "state", importByID)
	register("aws_scheduler_schedule", "scheduler", `^`+name+`/`+name+`$`, "state target_service", 0)

	// AWS services and Organizations add a prefix to the plans they manage.
	register("aws_backup_plan", "backup", `^(?:[a-z]+/)*`+uuid+`$`, "rule_count copy_action_count continuous_backup_rule_count delete_after_days cold_storage_after_days", importByID)
	// AWS documents no format for selection IDs, so allow the same prefix.
	register("aws_backup_selection", "backup", `^(?:[a-z]+/)*`+uuid+`$`, "resource_count excluded_resource_count tag_condition_count all_resources", 0)
	register("aws_backup_vault_lock_configuration", "backup", `^[A-Za-z0-9_-]{2,50}$`, "min_retention_days max_retention_days compliance_mode", 0)

	// State records only the resource ID of a target and only the name of a
	// policy. The dimension separates a resource ID from a policy name.
	const target = `[a-z0-9-]+/[^[:cntrl:]]+/[a-zA-Z0-9-]+:[A-Za-z0-9-]+:[A-Za-z0-9]+`
	register("aws_appautoscaling_target", "appautoscaling", `^`+target+`$`, "min_capacity max_capacity dynamic_scaling_in_suspended dynamic_scaling_out_suspended scheduled_scaling_suspended", 0)
	register("aws_appautoscaling_policy", "appautoscaling", `^`+target+`/[^[:cntrl:]]{1,256}$`, "policy_type target_value disable_scale_in scale_in_cooldown scale_out_cooldown adjustment_type metric_aggregation_type", 0)
}
