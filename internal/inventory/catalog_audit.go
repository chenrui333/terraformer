// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	// hashicorp/aws 6.75.0 reads groups and standard vaults by name and
	// flow logs by FlowLogId.
	register("aws_cloudwatch_log_group", "logs", `^[a-zA-Z0-9_./#-]{1,512}$`, "log_group_class retention_in_days deletion_protection_enabled kms_key_id", 0)
	register("aws_flow_log", "vpc_network", `^fl-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "status traffic_type log_destination_type destination_bucket max_aggregation_interval", importByID)
	register("aws_backup_vault", "backup", `^[A-Za-z0-9_-]{2,50}$`, "state locked min_retention_days max_retention_days kms_key_arn", importByID)
}
