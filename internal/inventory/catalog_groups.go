// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	Register("aws_elasticache_subnet_group", Capability{Service: "elasticache", Fields: []string{"supported_network_types", "availability_zone_count"}, StateID: lazyregexp.New(`^[a-z0-9][a-z0-9-]{0,254}$`), ImportByID: true})
	Register("aws_elasticache_parameter_group", Capability{Service: "elasticache", Fields: []string{"family", "is_global"}, StateID: lazyregexp.New(`^[a-z0-9][a-z0-9.-]{0,254}$`), ImportByID: true})
	// Databases also link to the default groups, whose names contain a colon.
	Register("aws_db_option_group", Capability{Service: "rds", Fields: []string{"engine", "major_engine_version", "option_names"}, StateID: lazyregexp.New(`^(?:default:)?[a-z][a-z0-9.-]{0,254}$`), ImportByID: true})
	Register("aws_rds_cluster_endpoint", Capability{Service: "rds", Fields: []string{"custom_endpoint_type", "static_member_count", "excluded_member_count", "status"}, StateID: lazyregexp.New(`^[a-z][a-z0-9-]{0,62}$`), ImportByID: true})
	// As for the other bucket settings, the bucket name allows state comparison
	// but does not show whether the bucket resource configures the rules inline.
	Register("aws_s3_bucket_lifecycle_configuration", Capability{Service: "s3", Fields: []string{"rule_count", "enabled_rule_count", "expiration_rule_count", "transition_storage_classes", "transition_default_minimum_object_size"}, StateID: lazyregexp.New(`^[A-Za-z0-9._-]{3,255}$`)})
}
