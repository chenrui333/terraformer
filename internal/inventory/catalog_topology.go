// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	const name = `[A-Za-z][A-Za-z0-9-]{0,62}`
	role := lazyregexp.New(`^` + name + `,arn:aws[a-z0-9-]*:iam::[0-9]{12}:role/(?:[!-+./-~-]+/)?[A-Za-z0-9_+=,.@-]{1,64}$`)
	Register("aws_rds_cluster_role_association", Capability{Service: "rds", StateID: role, Fields: []string{"feature_name", "status"}})
	Register("aws_db_instance_role_association", Capability{Service: "rds", StateID: role, Fields: []string{"feature_name", "status"}})
	Register("aws_db_proxy_endpoint", Capability{Service: "rds", StateID: lazyregexp.New(`^` + name + `/` + name + `$`), Fields: []string{"target_role", "status", "endpoint_network_type"}})
	Register("aws_db_event_subscription", Capability{Service: "rds", StateID: lazyregexp.New(`^[A-Za-z][A-Za-z0-9-]{0,254}$`), Fields: []string{"enabled", "source_type", "event_categories", "source_count", "status"}})
	Register("aws_elasticache_serverless_cache", Capability{Service: "elasticache", StateID: lazyregexp.New(`^[a-z][a-z0-9-]{0,39}$`), Fields: []string{"engine", "major_engine_version", "status", "network_type", "snapshot_retention_limit",
		"data_storage_minimum", "data_storage_maximum", "ecpu_per_second_minimum", "ecpu_per_second_maximum"}})
	Register("aws_elasticache_user", Capability{Service: "elasticache", StateID: lazyregexp.New(`^[A-Za-z][A-Za-z0-9-]{0,39}$`), Fields: []string{"engine", "status", "authentication_type", "password_count"}})
	Register("aws_elasticache_user_group", Capability{Service: "elasticache", StateID: lazyregexp.New(`^[A-Za-z][A-Za-z0-9-]{0,39}$`), Fields: []string{"engine", "status", "user_count"}})
}
