// SPDX-License-Identifier: Apache-2.0

package inventory

// These observations do not establish safe adoption, even with a stable ID.
func init() {
	snapshot := `^[a-zA-Z][a-zA-Z0-9-]{0,254}$`
	for _, kind := range []string{"aws_db_snapshot", "aws_db_cluster_snapshot"} {
		register(kind, "rds", snapshot, "engine engine_version encrypted status", 0)
	}
	register("aws_rds_global_cluster", "rds", `^[a-zA-Z][a-zA-Z0-9-]{0,62}$`, "engine engine_version encrypted status deletion_protection", global)
	register("aws_dynamodb_global_table", "dynamodb", `^[A-Za-z0-9_.-]{3,255}$`, "replica_count", 0)
	register("aws_elasticache_cluster", "elasticache", `^[a-z][a-z0-9-]{0,49}$`, "engine engine_version node_type status transit_encryption_enabled at_rest_encryption_enabled num_cache_nodes snapshot_retention_limit", 0)
	register("aws_elasticache_global_replication_group", "elasticache", `^[a-z][a-z0-9-]{0,66}$`, "engine engine_version status transit_encryption_enabled", global)
	register("aws_opensearch_outbound_connection", "opensearch", `^[A-Za-z0-9-]+$`, "connection_mode status", 0)
	register("aws_dms_event_subscription", "dms", `^[A-Za-z][A-Za-z0-9-]{0,254}$`, "enabled source_type status", 0)
}
