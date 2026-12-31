// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	const (
		id        = `-(?:[0-9a-f]{8}|[0-9a-f]{17})$`
		database  = `^[a-z][a-z0-9-]{0,62}$`
		printable = `^[^[:cntrl:]]{1,255}$`
		partition = `^arn:aws(?:-[a-z]+)*:`
		scoped    = `:[a-z0-9-]+:[0-9]{12}:`
		uuid      = `^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`
	)
	Register("aws_instance", Capability{Service: "ec2_instance", StateID: lazyregexp.New(`^i` + id),
		fields: "instance_type instance_lifecycle tenancy ebs_optimized monitoring source_dest_check hibernation cpu_core_count cpu_threads_per_core http_endpoint http_tokens http_put_response_hop_limit instance_metadata_tags"})
	Register("aws_ebs_volume", Capability{Service: "ebs", StateID: lazyregexp.New(`^vol` + id),
		fields: "type size iops throughput encrypted multi_attach_enabled availability_zone_id"})
	// EC2 hides the snapshots of Fast Launch and other managed resources, and
	// DescribeSnapshots has no option to include them.
	Register("aws_ebs_snapshot", Capability{Service: "ebs", Partial: true, StateID: lazyregexp.New(`^snap` + id), fields: "volume_size encrypted storage_tier"})
	Register("aws_network_interface", Capability{Service: "eni", StateID: lazyregexp.New(`^eni` + id),
		fields: "interface_type source_dest_check private_ip_count ipv6_address_count"})
	Register("aws_placement_group", Capability{Service: "ec2", StateID: lazyregexp.New(printable), fields: "strategy partition_count spread_level"})
	Register("aws_launch_configuration", Capability{Service: "auto_scaling", StateID: lazyregexp.New(printable),
		fields: "instance_type ebs_optimized associate_public_ip_address enable_monitoring placement_tenancy spot_price http_endpoint http_tokens http_put_response_hop_limit"})

	Register("aws_docdb_cluster", Capability{Service: "docdb", StateID: lazyregexp.New(database),
		fields: "engine_version encrypted port parameter_group backup_retention_period deletion_protection storage_type network_type enabled_log_exports serverless_min_capacity serverless_max_capacity"})
	Register("aws_neptune_cluster", Capability{Service: "neptune", StateID: lazyregexp.New(database),
		fields: "engine_version encrypted port parameter_group backup_retention_period deletion_protection storage_type network_type enabled_log_exports serverless_min_capacity serverless_max_capacity iam_database_authentication_enabled copy_tags_to_snapshot"})
	Register("aws_docdb_cluster_instance", Capability{Service: "docdb", StateID: lazyregexp.New(database),
		fields: "engine_version instance_class cluster_identifier promotion_tier auto_minor_version_upgrade copy_tags_to_snapshot performance_insights_enabled"})
	Register("aws_neptune_cluster_instance", Capability{Service: "neptune", StateID: lazyregexp.New(database),
		fields: "engine_version instance_class cluster_identifier promotion_tier auto_minor_version_upgrade publicly_accessible parameter_group"})
	Register("aws_redshift_cluster", Capability{Service: "redshift", StateID: lazyregexp.New(database),
		fields: "node_type number_of_nodes encrypted publicly_accessible enhanced_vpc_routing allow_version_upgrade cluster_version parameter_group port multi_az automated_snapshot_retention_period manual_snapshot_retention_period maintenance_track_name"})

	Register("aws_cloudwatch_metric_alarm", Capability{Service: "cloudwatch", StateID: lazyregexp.New(printable),
		fields: "comparison_operator evaluation_periods datapoints_to_alarm metric_name namespace period statistic extended_statistic threshold treat_missing_data unit metric_query_count actions_enabled alarm_action_count ok_action_count insufficient_data_action_count"})
	Register("aws_cloudwatch_composite_alarm", Capability{Service: "cloudwatch", StateID: lazyregexp.New(printable),
		fields: "actions_enabled alarm_action_count ok_action_count insufficient_data_action_count suppressor_wait_period suppressor_extension_period"})
	Register("aws_cloudtrail", Capability{Service: "cloudtrail", StateID: lazyregexp.New(partition + `cloudtrail` + scoped + `trail/[A-Za-z0-9._-]{3,128}$`),
		fields: "is_multi_region_trail is_organization_trail include_global_service_events enable_log_file_validation cloudwatch_logs_configured"})
	Register("aws_kinesis_stream", Capability{Service: "kinesis", StateID: lazyregexp.New(partition + `kinesis` + scoped + `stream/[A-Za-z0-9_.-]{1,128}$`),
		fields: "shard_count retention_period encryption_type stream_mode max_record_size_in_kib"})
	Register("aws_sfn_state_machine", Capability{Service: "sfn", ImportByID: true, StateID: lazyregexp.New(partition + `states` + scoped + `stateMachine:[^:[:cntrl:]]{1,80}$`), fields: "type"})

	Register("aws_api_gateway_rest_api", Capability{Service: "api_gateway", StateID: lazyregexp.New(`^[a-z0-9]{1,40}$`),
		fields: "api_key_source endpoint_types ip_address_type disable_execute_api_endpoint minimum_compression_size binary_media_type_count", ImportByID: true})
	Register("aws_apigatewayv2_api", Capability{Service: "api_gatewayv2", StateID: lazyregexp.New(`^[a-z0-9]{1,40}$`),
		fields: "protocol_type ip_address_type disable_execute_api_endpoint route_selection_expression api_key_selection_expression cors_configured", ImportByID: true})
	Register("aws_elb", Capability{Service: "elb", StateID: lazyregexp.New(`^[A-Za-z0-9-]{1,32}$`),
		fields: "internal listener_count healthy_threshold unhealthy_threshold health_check_interval health_check_timeout"})
	Register("aws_wafv2_web_acl", Capability{Service: "wafv2_regional", StateID: lazyregexp.New(uuid), fields: "scope default_action rule_count capacity"})
	Register("aws_wafv2_ip_set", Capability{Service: "wafv2_regional", StateID: lazyregexp.New(uuid), fields: "scope ip_address_version address_count"})
	Register("aws_iam_account_password_policy", Capability{Service: "iam", Global: true, StateID: lazyregexp.New(`^iam-account-password-policy$`),
		fields: "minimum_password_length max_password_age password_reuse_prevention hard_expiry allow_users_to_change_password require_lowercase_characters require_uppercase_characters require_numbers require_symbols"})
}
