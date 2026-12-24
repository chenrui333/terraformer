// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

func init() {
	group := regexp.MustCompile(`^[a-z][a-z0-9.-]{0,254}$`)
	Register("aws_db_subnet_group", Capability{Service: "rds", StateID: regexp.MustCompile(`^[A-Za-z0-9_. -]{1,255}$`), ImportByID: true})
	Register("aws_db_parameter_group", Capability{Service: "rds", Fields: []string{"family"}, StateID: group, ImportByID: true})
	Register("aws_rds_cluster_parameter_group", Capability{Service: "rds", Fields: []string{"family"}, StateID: group, ImportByID: true})
	Register("aws_rds_cluster_instance", Capability{Service: "rds", Fields: []string{"engine", "engine_version", "instance_class", "cluster_identifier"}, StateID: regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`), ImportByID: true})
	Register("aws_db_proxy", Capability{Service: "rds", Fields: []string{"engine_family", "require_tls"}, StateID: regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,62}$`)})
	Register("aws_elasticache_replication_group", Capability{Service: "elasticache", Fields: []string{"engine", "at_rest_encryption_enabled", "transit_encryption_enabled", "multi_az"}, StateID: regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)})
	// Domain import takes a name but provider state records the ARN.
	Register("aws_opensearch_domain", Capability{Service: "opensearch", Fields: []string{"engine_version", "encrypted"}, StateID: regexp.MustCompile(`^arn:aws[a-z-]*:es:[a-z0-9-]+:[0-9]{12}:domain/[a-z][a-z0-9-]{2,27}$`)})
	Register("aws_dynamodb_table", Capability{Service: "dynamodb", Fields: []string{"billing_mode", "deletion_protection_enabled"}, StateID: regexp.MustCompile(`^[A-Za-z0-9_.-]{3,255}$`), ImportByID: true})
	bucket := regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	Register("aws_s3_bucket", Capability{Service: "s3", StateID: bucket, ImportByID: true})
	Register("aws_s3_bucket_replication_configuration", Capability{Service: "s3", Fields: []string{"rule_count"}, StateID: bucket})
	dmsID := regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,254}$`)
	Register("aws_dms_replication_subnet_group", Capability{Service: "dms", StateID: dmsID, ImportByID: true})
	Register("aws_dms_replication_instance", Capability{Service: "dms", Fields: []string{"instance_class", "engine_version", "multi_az"}, StateID: dmsID, ImportByID: true})
	Register("aws_dms_replication_task", Capability{Service: "dms", Fields: []string{"migration_type"}, StateID: dmsID})
	Register("aws_dms_replication_config", Capability{Service: "dms", Fields: []string{"replication_type"}, StateID: regexp.MustCompile(`^arn:aws[a-z-]*:dms:[a-z0-9-]+:[0-9]{12}:replication-config:[a-zA-Z0-9-]+$`)})
}
