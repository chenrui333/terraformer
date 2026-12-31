// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	group := `^[a-z][a-z0-9.-]{0,254}$`
	register("aws_db_subnet_group", "rds", `^[A-Za-z0-9_. -]{1,255}$`, "supported_network_types availability_zone_count", importByID)
	register("aws_db_parameter_group", "rds", group, "family default_group", importByID)
	register("aws_rds_cluster_parameter_group", "rds", group, "family default_group", importByID)
	register("aws_rds_cluster_instance", "rds", `^[a-z][a-z0-9-]{0,62}$`, "engine engine_version instance_class cluster_identifier publicly_accessible promotion_tier", importByID)
	register("aws_db_proxy", "rds", `^[A-Za-z][A-Za-z0-9-]{0,62}$`, "engine_family require_tls idle_client_timeout", importByID)
	register("aws_db_proxy_target", "rds", `^[A-Za-z][A-Za-z0-9-]{0,62}/default/(RDS_INSTANCE|TRACKED_CLUSTER|RDS_SERVERLESS_ENDPOINT)/[a-zA-Z][a-zA-Z0-9-]{0,62}$`, "target_type", 0)
	register("aws_elasticache_replication_group", "elasticache", `^[a-z][a-z0-9-]{0,39}$`, "engine at_rest_encryption_enabled storage_encryption_type transit_encryption_enabled multi_az cluster_enabled cluster_mode automatic_failover node_type shard_count member_count global_role auth_token_enabled snapshot_retention_limit network_type", 0)
	// Domain import takes a name but provider state records the ARN.
	register("aws_opensearch_domain", "opensearch", `^arn:aws[a-z-]*:es:[a-z0-9-]+:[0-9]{12}:domain/[a-z][a-z0-9-]{2,27}$`, "engine_version encrypted node_to_node_encryption enforce_https tls_policy instance_type instance_count zone_awareness_enabled availability_zone_count multi_az_with_standby_enabled dedicated_master_enabled dedicated_master_count ebs_volume_type ebs_volume_size ebs_iops advanced_security_enabled enabled_log_types", 0)
	register("aws_dynamodb_table", "dynamodb", `^[A-Za-z0-9_.-]{3,255}$`, "billing_mode deletion_protection_enabled sse_type stream_view_type table_class global_secondary_index_count", importByID)
	// Pre-March 2018 us-east-1 buckets can have uppercase letters,
	// underscores and up to 255 characters. Preserve case for state matching.
	bucket := `^[A-Za-z0-9._-]{3,255}$`
	register("aws_s3_bucket", "s3", bucket, "", importByID)
	register("aws_s3_bucket_replication_configuration", "s3", bucket, "rule_count enabled_rule_count kms_source_rule_count", 0)
	// Bucket names allow state comparison but neither default controls nor
	// a policy exposure flag establish configuration for adoption.
	register("aws_s3_bucket_ownership_controls", "s3", bucket, "object_ownership", 0)
	register("aws_s3_bucket_public_access_block", "s3", bucket, "block_public_acls ignore_public_acls block_public_policy restrict_public_buckets", 0)
	register("aws_s3_bucket_policy", "s3", bucket, "is_public", 0)
	// Expected-owner suffixes must agree with the binding before comparison.
	// A match does not distinguish explicit encryption from automatic SSE-S3.
	register("aws_s3_bucket_versioning", "s3", bucket, "status mfa_delete", 0)
	register("aws_s3_bucket_server_side_encryption_configuration", "s3", bucket, "algorithm bucket_key_enabled", 0)
	register("aws_dms_replication_subnet_group", "dms", `^[a-z0-9._-]{1,255}$`, "supported_network_types availability_zone_count", importByID)
	register("aws_dms_replication_instance", "dms", `^[A-Za-z][A-Za-z0-9-]{0,254}$`, "instance_class engine_version multi_az allocated_storage publicly_accessible", importByID)
	register("aws_dms_replication_config", "dms", `^arn:aws[a-z-]*:dms:[a-z0-9-]+:[0-9]{12}:replication-config:[a-zA-Z0-9-]+$`, "replication_type", 0)
}
