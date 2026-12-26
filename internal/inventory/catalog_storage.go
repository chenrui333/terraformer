// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

// These observations do not establish safe adoption, even with a stable ID.
func init() {
	snapshot := lazyregexp.New(`^[a-zA-Z][a-zA-Z0-9-]{0,254}$`)
	for _, kind := range []string{"aws_db_snapshot", "aws_db_cluster_snapshot"} {
		Register(kind, Capability{Service: "rds", Fields: []string{"engine", "engine_version", "encrypted", "status"}, StateID: snapshot})
	}
	Register("aws_rds_global_cluster", Capability{Service: "rds", Global: true, Fields: []string{"engine", "engine_version", "encrypted", "status", "deletion_protection"}, StateID: lazyregexp.New(`^[a-zA-Z][a-zA-Z0-9-]{0,62}$`)})
	Register("aws_dynamodb_global_table", Capability{Service: "dynamodb", Fields: []string{"replica_count"}, StateID: lazyregexp.New(`^[A-Za-z0-9_.-]{3,255}$`)})
	Register("aws_elasticache_cluster", Capability{Service: "elasticache", Fields: []string{"engine", "engine_version", "node_type", "status", "transit_encryption_enabled", "at_rest_encryption_enabled", "num_cache_nodes", "snapshot_retention_limit"}, StateID: lazyregexp.New(`^[a-z][a-z0-9-]{0,49}$`)})
	Register("aws_elasticache_global_replication_group", Capability{Service: "elasticache", Global: true, Fields: []string{"engine", "engine_version", "status", "transit_encryption_enabled"}, StateID: lazyregexp.New(`^[a-z][a-z0-9-]{0,66}$`)})
	Register("aws_opensearch_outbound_connection", Capability{Service: "opensearch", Fields: []string{"connection_mode", "status"}, StateID: lazyregexp.New(`^[A-Za-z0-9-]+$`)})
	Register("aws_dms_event_subscription", Capability{Service: "dms", Fields: []string{"enabled", "source_type", "status"}, StateID: lazyregexp.New(`^[A-Za-z][A-Za-z0-9-]{0,254}$`)})
}
