// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	register("aws_vpc", "vpc", `^vpc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "cidr tenancy secondary_cidrs", importByID)
	register("aws_subnet", "subnet", `^subnet-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "cidr public_ip_on_launch zone_id assign_ipv6_address_on_creation enable_dns64 ipv6_native", importByID)
	register("aws_security_group", "sg", `^sg-(?:[0-9a-f]{8}|[0-9a-f]{17})$`, "ingress_rule_count egress_rule_count public_ingress", importByID)
	register("aws_iam_role", "iam", `^[a-zA-Z0-9_+=,.@-]{1,64}$`, "path max_session_seconds", global|importByID)
	register("aws_db_instance", "rds", `^db-[A-Z0-9]{26}$`, "engine engine_version instance_class encrypted multi_az storage_type parameter_group option_group backup_retention_period deletion_protection publicly_accessible auto_minor_version_upgrade iam_database_authentication_enabled allocated_storage max_allocated_storage iops network_type enabled_log_exports", 0)
	register("aws_rds_cluster", "rds", `^[a-z][a-z0-9-]{0,62}$`, "engine engine_version encrypted port parameter_group backup_retention_period deletion_protection iam_database_authentication_enabled engine_mode storage_type serverless_min_capacity serverless_max_capacity enabled_log_exports", 0)
}
