// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const (
		id        = `-(?:[0-9a-f]{8}|[0-9a-f]{17})$`
		database  = `^[a-z][a-z0-9-]{0,62}$`
		printable = `^[^[:cntrl:]]{1,255}$`
		partition = `^arn:aws(?:-[a-z]+)*:`
		scoped    = `:[a-z0-9-]+:[0-9]{12}:`
		uuid      = `^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`
	)
	register("aws_instance", "ec2_instance", `^i`+id, "instance_type instance_lifecycle tenancy ebs_optimized monitoring source_dest_check hibernation cpu_core_count cpu_threads_per_core http_endpoint http_tokens http_put_response_hop_limit instance_metadata_tags", 0)
	register("aws_ebs_volume", "ebs", `^vol`+id, "type size iops throughput encrypted multi_attach_enabled availability_zone_id", 0)
	// EC2 hides the snapshots of Fast Launch and other managed resources, and
	// DescribeSnapshots has no option to include them.
	register("aws_ebs_snapshot", "ebs", `^snap`+id, "volume_size encrypted storage_tier", partial)
	register("aws_network_interface", "eni", `^eni`+id, "interface_type source_dest_check private_ip_count ipv6_address_count", 0)
	register("aws_placement_group", "ec2", printable, "strategy partition_count spread_level", 0)
	register("aws_launch_configuration", "auto_scaling", printable, "instance_type ebs_optimized associate_public_ip_address enable_monitoring placement_tenancy spot_price http_endpoint http_tokens http_put_response_hop_limit", 0)

	register("aws_docdb_cluster", "docdb", database, "engine_version encrypted port parameter_group backup_retention_period deletion_protection storage_type network_type enabled_log_exports serverless_min_capacity serverless_max_capacity", 0)
	register("aws_neptune_cluster", "neptune", database, "engine_version encrypted port parameter_group backup_retention_period deletion_protection storage_type network_type enabled_log_exports serverless_min_capacity serverless_max_capacity iam_database_authentication_enabled copy_tags_to_snapshot", 0)
	register("aws_docdb_cluster_instance", "docdb", database, "engine_version instance_class cluster_identifier promotion_tier auto_minor_version_upgrade copy_tags_to_snapshot performance_insights_enabled", 0)
	register("aws_neptune_cluster_instance", "neptune", database, "engine_version instance_class cluster_identifier promotion_tier auto_minor_version_upgrade publicly_accessible parameter_group", 0)
	register("aws_redshift_cluster", "redshift", database, "node_type number_of_nodes encrypted publicly_accessible enhanced_vpc_routing allow_version_upgrade cluster_version parameter_group port multi_az automated_snapshot_retention_period manual_snapshot_retention_period maintenance_track_name", 0)

	register("aws_cloudwatch_metric_alarm", "cloudwatch", printable, "comparison_operator evaluation_periods datapoints_to_alarm metric_name namespace period statistic extended_statistic threshold treat_missing_data unit metric_query_count actions_enabled alarm_action_count ok_action_count insufficient_data_action_count", 0)
	register("aws_cloudwatch_composite_alarm", "cloudwatch", printable, "actions_enabled alarm_action_count ok_action_count insufficient_data_action_count suppressor_wait_period suppressor_extension_period", 0)
	register("aws_cloudtrail", "cloudtrail", partition+`cloudtrail`+scoped+`trail/[A-Za-z0-9._-]{3,128}$`, "is_multi_region_trail is_organization_trail include_global_service_events enable_log_file_validation cloudwatch_logs_configured", 0)
	register("aws_kinesis_stream", "kinesis", partition+`kinesis`+scoped+`stream/[A-Za-z0-9_.-]{1,128}$`, "shard_count retention_period encryption_type stream_mode max_record_size_in_kib", 0)
	register("aws_sfn_state_machine", "sfn", partition+`states`+scoped+`stateMachine:[^:[:cntrl:]]{1,80}$`, "type", importByID)

	register("aws_api_gateway_rest_api", "api_gateway", `^[a-z0-9]{1,40}$`, "api_key_source endpoint_types ip_address_type disable_execute_api_endpoint minimum_compression_size binary_media_type_count", importByID)
	register("aws_apigatewayv2_api", "api_gatewayv2", `^[a-z0-9]{1,40}$`, "protocol_type ip_address_type disable_execute_api_endpoint route_selection_expression api_key_selection_expression cors_configured", importByID)
	register("aws_elb", "elb", `^[A-Za-z0-9-]{1,32}$`, "internal listener_count healthy_threshold unhealthy_threshold health_check_interval health_check_timeout", 0)
	register("aws_wafv2_web_acl", "wafv2_regional", uuid, "scope default_action rule_count capacity", 0)
	register("aws_wafv2_ip_set", "wafv2_regional", uuid, "scope ip_address_version address_count", 0)
	register("aws_iam_account_password_policy", "iam", `^iam-account-password-policy$`, "minimum_password_length max_password_age password_reuse_prevention hard_expiry allow_users_to_change_password require_lowercase_characters require_uppercase_characters require_numbers require_symbols", global)
}
