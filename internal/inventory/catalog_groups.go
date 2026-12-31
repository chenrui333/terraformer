// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	register("aws_elasticache_subnet_group", "elasticache", `^[a-z0-9][a-z0-9-]{0,254}$`, "supported_network_types availability_zone_count", importByID)
	register("aws_elasticache_parameter_group", "elasticache", `^[a-z0-9][a-z0-9.-]{0,254}$`, "family is_global", importByID)
	// Databases also link to the default groups, whose names contain a colon.
	register("aws_db_option_group", "rds", `^(?:default:)?[a-z][a-z0-9.-]{0,254}$`, "engine major_engine_version option_names", importByID)
	register("aws_rds_cluster_endpoint", "rds", `^[a-z][a-z0-9-]{0,62}$`, "custom_endpoint_type static_member_count excluded_member_count status", importByID)
	// As for the other bucket settings, the bucket name allows state comparison
	// but does not show whether the bucket resource configures the rules inline.
	register("aws_s3_bucket_lifecycle_configuration", "s3", `^[A-Za-z0-9._-]{3,255}$`, "rule_count enabled_rule_count expiration_rule_count transition_storage_classes transition_default_minimum_object_size", 0)
}
