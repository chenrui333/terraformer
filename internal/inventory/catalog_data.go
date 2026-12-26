// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

func init() {
	group := regexp.MustCompile(`^[a-z][a-z0-9.-]{0,254}$`)
	Register("aws_db_subnet_group", Capability{Service: "rds", Fields: []string{"supported_network_types", "availability_zone_count"}, StateID: regexp.MustCompile(`^[A-Za-z0-9_. -]{1,255}$`), ImportByID: true})
	Register("aws_db_parameter_group", Capability{Service: "rds", Fields: []string{"family", "default_group"}, StateID: group, ImportByID: true})
	Register("aws_rds_cluster_parameter_group", Capability{Service: "rds", Fields: []string{"family", "default_group"}, StateID: group, ImportByID: true})
	Register("aws_rds_cluster_instance", Capability{Service: "rds", Fields: []string{"engine", "engine_version", "instance_class", "cluster_identifier", "publicly_accessible", "promotion_tier"}, StateID: regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`), ImportByID: true})
	Register("aws_db_proxy", Capability{Service: "rds", Fields: []string{"engine_family", "require_tls", "idle_client_timeout"}, StateID: regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,62}$`)})
	Register("aws_db_proxy_target", Capability{Service: "rds", Fields: []string{"target_type"}, StateID: regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,62}/default/(RDS_INSTANCE|TRACKED_CLUSTER|RDS_SERVERLESS_ENDPOINT)/[a-zA-Z][a-zA-Z0-9-]{0,62}$`)})
	Register("aws_elasticache_replication_group", Capability{Service: "elasticache", Fields: []string{"engine", "at_rest_encryption_enabled", "storage_encryption_type", "transit_encryption_enabled", "multi_az", "cluster_enabled", "cluster_mode", "automatic_failover", "node_type", "shard_count", "member_count", "global_role", "auth_token_enabled", "snapshot_retention_limit", "network_type"}, StateID: regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)})
	// Domain import takes a name but provider state records the ARN.
	Register("aws_opensearch_domain", Capability{Service: "opensearch", Fields: []string{"engine_version", "encrypted", "node_to_node_encryption", "enforce_https", "tls_policy", "instance_type", "instance_count", "zone_awareness_enabled", "availability_zone_count", "multi_az_with_standby_enabled", "dedicated_master_enabled", "dedicated_master_count", "ebs_volume_type", "ebs_volume_size", "ebs_iops", "advanced_security_enabled", "enabled_log_types"}, StateID: regexp.MustCompile(`^arn:aws[a-z-]*:es:[a-z0-9-]+:[0-9]{12}:domain/[a-z][a-z0-9-]{2,27}$`)})
	Register("aws_dynamodb_table", Capability{Service: "dynamodb", Fields: []string{"billing_mode", "deletion_protection_enabled", "sse_type", "stream_view_type", "table_class", "global_secondary_index_count"}, StateID: regexp.MustCompile(`^[A-Za-z0-9_.-]{3,255}$`), ImportByID: true})
	// Pre-March 2018 us-east-1 buckets can have uppercase letters,
	// underscores and up to 255 characters. Preserve case for state matching.
	bucket := regexp.MustCompile(`^[A-Za-z0-9._-]{3,255}$`)
	Register("aws_s3_bucket", Capability{Service: "s3", StateID: bucket, ImportByID: true})
	Register("aws_s3_bucket_replication_configuration", Capability{Service: "s3", Fields: []string{"rule_count", "enabled_rule_count", "kms_source_rule_count"}, StateID: bucket})
	// Bucket names allow state comparison but neither default controls nor
	// a policy exposure flag establish configuration for adoption.
	Register("aws_s3_bucket_ownership_controls", Capability{Service: "s3", Fields: []string{"object_ownership"}, StateID: bucket})
	Register("aws_s3_bucket_public_access_block", Capability{Service: "s3", Fields: []string{"block_public_acls", "ignore_public_acls", "block_public_policy", "restrict_public_buckets"}, StateID: bucket})
	Register("aws_s3_bucket_policy", Capability{Service: "s3", Fields: []string{"is_public"}, StateID: bucket})
	// Expected-owner suffixes must agree with the binding before comparison.
	// A match does not distinguish explicit encryption from automatic SSE-S3.
	Register("aws_s3_bucket_versioning", Capability{Service: "s3", Fields: []string{"status", "mfa_delete"}, StateID: bucket})
	Register("aws_s3_bucket_server_side_encryption_configuration", Capability{Service: "s3", Fields: []string{"algorithm", "bucket_key_enabled"}, StateID: bucket})
	Register("aws_dms_replication_subnet_group", Capability{Service: "dms", Fields: []string{"supported_network_types", "availability_zone_count"}, StateID: regexp.MustCompile(`^[a-z0-9._-]{1,255}$`), ImportByID: true})
	Register("aws_dms_replication_instance", Capability{Service: "dms", Fields: []string{"instance_class", "engine_version", "multi_az", "allocated_storage", "publicly_accessible"}, StateID: regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,254}$`), ImportByID: true})
	Register("aws_dms_replication_config", Capability{Service: "dms", Fields: []string{"replication_type"}, StateID: regexp.MustCompile(`^arn:aws[a-z-]*:dms:[a-z0-9-]+:[0-9]{12}:replication-config:[a-zA-Z0-9-]+$`)})
}
