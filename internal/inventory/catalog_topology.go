// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const name = `[A-Za-z][A-Za-z0-9-]{0,62}`
	role := `^` + name + `,arn:aws[a-z0-9-]*:iam::[0-9]{12}:role/(?:[!-+./-~-]+/)?[A-Za-z0-9_+=,.@-]{1,64}$`
	register("aws_rds_cluster_role_association", "rds", role, "feature_name status", 0)
	register("aws_db_instance_role_association", "rds", role, "feature_name status", 0)
	register("aws_db_proxy_endpoint", "rds", `^`+name+`/`+name+`$`, "target_role status endpoint_network_type", importByID)
	register("aws_db_event_subscription", "rds", `^[A-Za-z][A-Za-z0-9-]{0,254}$`, "enabled source_type event_categories source_count status", 0)
	register("aws_elasticache_serverless_cache", "elasticache", `^[a-z][a-z0-9-]{0,39}$`, "engine major_engine_version status network_type snapshot_retention_limit data_storage_minimum data_storage_maximum ecpu_per_second_minimum ecpu_per_second_maximum", 0)
	register("aws_elasticache_user", "elasticache", `^[A-Za-z][A-Za-z0-9-]{0,39}$`, "engine status authentication_type password_count", 0)
	register("aws_elasticache_user_group", "elasticache", `^[A-Za-z][A-Za-z0-9-]{0,39}$`, "engine status user_count", 0)
}
