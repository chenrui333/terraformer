// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	Register("aws_vpc", Capability{Service: "vpc", Fields: []string{"cidr", "tenancy", "secondary_cidrs"}, StateID: lazyregexp.New(`^vpc-(?:[0-9a-f]{8}|[0-9a-f]{17})$`), ImportByID: true})
	Register("aws_subnet", Capability{Service: "subnet", Fields: []string{"cidr", "public_ip_on_launch", "zone_id", "assign_ipv6_address_on_creation", "enable_dns64", "ipv6_native"}, StateID: lazyregexp.New(`^subnet-(?:[0-9a-f]{8}|[0-9a-f]{17})$`), ImportByID: true})
	Register("aws_security_group", Capability{Service: "sg", Fields: []string{"ingress_rule_count", "egress_rule_count", "public_ingress"}, StateID: lazyregexp.New(`^sg-(?:[0-9a-f]{8}|[0-9a-f]{17})$`), ImportByID: true})
	Register("aws_iam_role", Capability{Service: "iam", Global: true, Fields: []string{"path", "max_session_seconds"}, StateID: lazyregexp.New(`^[a-zA-Z0-9_+=,.@-]{1,64}$`), ImportByID: true})
	Register("aws_db_instance", Capability{Service: "rds", Fields: []string{"engine", "engine_version", "instance_class", "encrypted", "multi_az", "storage_type", "parameter_group", "option_group",
		"backup_retention_period", "deletion_protection", "publicly_accessible", "auto_minor_version_upgrade", "iam_database_authentication_enabled",
		"allocated_storage", "max_allocated_storage", "iops", "network_type", "enabled_log_exports"}, StateID: lazyregexp.New(`^db-[A-Z0-9]{26}$`)})
	Register("aws_rds_cluster", Capability{Service: "rds", Fields: []string{"engine", "engine_version", "encrypted", "port", "parameter_group",
		"backup_retention_period", "deletion_protection", "iam_database_authentication_enabled", "engine_mode", "storage_type",
		"serverless_min_capacity", "serverless_max_capacity", "enabled_log_exports"}, StateID: lazyregexp.New(`^[a-z][a-z0-9-]{0,62}$`), ImportByID: true})
}
