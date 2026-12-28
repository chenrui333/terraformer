# AWS inventory capabilities

Generated with `python3 tests/providers/inventory_capabilities.py`. Do not edit by hand.

Each row is an AWS type registered for **offline** snapshots. This is not a list of all
Terraformer importers or all AWS provider resources. Counts are independent.

- **Full / Core**: discovery reader linked in the default build / `infra -aws-core`.
  A reader does not guarantee permissions, completeness or ownership. Builds without
  AWS have no AWS readers.
- **Empty**: the offline comparator accepts identical, complete empty collections
  in the correct scope. This exercises no resource pairs.
- **Compare**: the comparator pairs identical synthetic account-owned observations
  without findings and detects presence drift when one is removed. For Lambda
  aliases and function URLs it reports an unknown presence instead.
- **Drift fields**: number of catalog fields individually changed on a paired
  observation and reported as drift by name. Each field must also compare equal
  for identical nonempty values. A missing field on one side or an explicit empty
  value on either side must produce an unknown finding. Omission on both sides
  must count as unobserved, with partial projection and no finding. Zero means
  the type declares no comparison fields. The total counts fields across types,
  not types or probe cases.
  Synthetic IDs and values exercise offline comparison, not live reader coverage,
  provider state validity, importability or full configuration parity.
- **Match**: the catalog defines a state identity pattern. Individual IDs and scope
  still have to match. A display name is not evidence of identity.
- **Import / Move proposal**: adoption allows this type of suggestion in principle.
  [Ownership, coverage and destination checks](adoption.md) can still withhold it.
  For each yes, a functional fixture scans a simulated API, asks for the block and plans
  it with Terraform and OpenTofu without changes, except for two settings of a secret
  that exist only in the state. For each no, the
  [adoption guide](adoption.md#why-other-types-are-withheld) gives the reasons.
- **Importer**: both the [AWS source scan](aws-gap-inventory.md) and [service guide](aws.md)
  list this type for Terraformer import. This is static evidence, not an upstream
  `ImportState` check or proof of a successful refresh. No means not confirmed by both.
- **Plan fixture**: a `P` claim in `tests/providers/pins.json` backed by a functional
  fixture expecting this type at the named version. This covers the import harness,
  not live AWS, every resource variant, or inventory/adoption behavior. Generating
  this report does not rerun the plans.

## Refresh

From the repository root, run `python3 tests/providers/inventory_capabilities.py`
with Go, Docker and Python 3.11+ and capture stdout in a temporary file. Replace
`docs/inventory-capabilities.md` only after success and review the diff. The AWS
inventory capabilities check uploads the generated file even on drift. After merging
parallel changes, use the artifact from the combined revision, not either branch's table.

## hashicorp/aws 6.75.0 — 191 registered types

| Type | Offline | Full | Core | Empty | Compare | Drift fields | Match | Import proposal | Move proposal | Importer | Plan fixture |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| **Total** | 191 | 191 | 6 | 191 | 191 | 752 | 191 | 44 | 48 | 190 | 190 |
| `aws_acm_certificate` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_api_gateway_rest_api` | yes | yes | no | yes | yes | 6 | yes | yes | yes | yes | yes |
| `aws_apigatewayv2_api` | yes | yes | no | yes | yes | 6 | yes | yes | yes | yes | yes |
| `aws_appautoscaling_policy` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_appautoscaling_target` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_autoscaling_group` | yes | yes | no | yes | yes | 7 | yes | no | yes | yes | yes |
| `aws_autoscaling_policy` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_autoscaling_schedule` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_backup_plan` | yes | yes | no | yes | yes | 5 | yes | yes | yes | yes | yes |
| `aws_backup_selection` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_backup_vault` | yes | yes | no | yes | yes | 5 | yes | yes | yes | yes | yes |
| `aws_backup_vault_lock_configuration` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_cloudfront_cache_policy` | yes | yes | no | yes | yes | 8 | yes | no | no | yes | yes |
| `aws_cloudfront_distribution` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_cloudfront_origin_access_control` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_cloudfront_origin_request_policy` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_cloudfront_response_headers_policy` | yes | yes | no | yes | yes | 9 | yes | no | no | yes | yes |
| `aws_cloudtrail` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_cloudwatch_composite_alarm` | yes | yes | no | yes | yes | 6 | yes | no | no | yes | yes |
| `aws_cloudwatch_event_archive` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_cloudwatch_event_bus` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_cloudwatch_event_rule` | yes | yes | no | yes | yes | 2 | yes | yes | yes | yes | yes |
| `aws_cloudwatch_log_group` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_cloudwatch_metric_alarm` | yes | yes | no | yes | yes | 16 | yes | no | no | yes | yes |
| `aws_customer_gateway` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_db_cluster_snapshot` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_db_event_subscription` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_db_instance` | yes | yes | yes | yes | yes | 18 | yes | no | yes | yes | yes |
| `aws_db_instance_role_association` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_db_option_group` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_db_parameter_group` | yes | yes | no | yes | yes | 2 | yes | yes | yes | yes | yes |
| `aws_db_proxy` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_db_proxy_endpoint` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_db_proxy_target` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_db_snapshot` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_db_subnet_group` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_dms_event_subscription` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_dms_replication_config` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_dms_replication_instance` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_dms_replication_subnet_group` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_docdb_cluster` | yes | yes | no | yes | yes | 11 | yes | no | no | yes | yes |
| `aws_docdb_cluster_instance` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_dynamodb_global_table` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_dynamodb_table` | yes | yes | no | yes | yes | 6 | yes | no | no | yes | yes |
| `aws_ebs_snapshot` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_ebs_volume` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_ec2_fleet` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_ec2_managed_prefix_list` | yes | yes | no | yes | yes | 3 | yes | yes | yes | yes | yes |
| `aws_ec2_transit_gateway` | yes | yes | no | yes | yes | 8 | yes | yes | yes | yes | yes |
| `aws_ec2_transit_gateway_peering_attachment` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_ec2_transit_gateway_route` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_ec2_transit_gateway_route_table` | yes | yes | no | yes | yes | 3 | yes | yes | yes | yes | yes |
| `aws_ec2_transit_gateway_route_table_association` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_ec2_transit_gateway_route_table_propagation` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_ec2_transit_gateway_vpc_attachment` | yes | yes | no | yes | yes | 2 | yes | yes | yes | yes | yes |
| `aws_ecr_lifecycle_policy` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_ecr_replication_configuration` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_ecr_repository` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_ecs_capacity_provider` | yes | yes | no | yes | yes | 4 | yes | yes | yes | yes | yes |
| `aws_ecs_cluster` | yes | yes | no | yes | yes | 0 | yes | yes | yes | yes | yes |
| `aws_ecs_cluster_capacity_providers` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_ecs_service` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_ecs_task_definition` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_efs_access_point` | yes | yes | no | yes | yes | 2 | yes | yes | yes | yes | yes |
| `aws_efs_file_system` | yes | yes | no | yes | yes | 5 | yes | yes | yes | yes | yes |
| `aws_efs_mount_target` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_efs_replication_configuration` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_egress_only_internet_gateway` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_eip` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_eks_access_entry` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_eks_access_policy_association` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_eks_addon` | yes | yes | no | yes | yes | 0 | yes | no | no | yes | yes |
| `aws_eks_cluster` | yes | yes | no | yes | yes | 10 | yes | no | yes | yes | yes |
| `aws_eks_fargate_profile` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_eks_identity_provider_config` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_eks_node_group` | yes | yes | no | yes | yes | 7 | yes | yes | yes | yes | yes |
| `aws_eks_pod_identity_association` | yes | yes | no | yes | yes | 4 | yes | yes | yes | yes | yes |
| `aws_elasticache_cluster` | yes | yes | no | yes | yes | 8 | yes | no | no | yes | yes |
| `aws_elasticache_global_replication_group` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_elasticache_parameter_group` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_elasticache_replication_group` | yes | yes | no | yes | yes | 15 | yes | no | no | yes | yes |
| `aws_elasticache_serverless_cache` | yes | yes | no | yes | yes | 9 | yes | no | no | yes | yes |
| `aws_elasticache_subnet_group` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_elasticache_user` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_elasticache_user_group` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_elb` | yes | yes | no | yes | yes | 6 | yes | no | no | yes | yes |
| `aws_flow_log` | yes | yes | no | yes | yes | 5 | yes | yes | yes | yes | yes |
| `aws_iam_account_password_policy` | yes | yes | no | yes | yes | 9 | yes | no | no | yes | yes |
| `aws_iam_group` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_iam_group_policy` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_iam_group_policy_attachment` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_iam_instance_profile` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_iam_openid_connect_provider` | yes | yes | no | yes | yes | 0 | yes | no | no | yes | yes |
| `aws_iam_policy` | yes | yes | no | yes | yes | 3 | yes | yes | yes | yes | yes |
| `aws_iam_role` | yes | yes | yes | yes | yes | 2 | yes | yes | yes | yes | yes |
| `aws_iam_role_policy` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_iam_role_policy_attachment` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_iam_user` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_iam_user_policy` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_iam_user_policy_attachment` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_instance` | yes | yes | no | yes | yes | 13 | yes | no | no | yes | yes |
| `aws_internet_gateway` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_kinesis_stream` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_kms_alias` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_kms_key` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_lambda_alias` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_lambda_event_source_mapping` | yes | yes | no | yes | yes | 13 | yes | no | no | yes | yes |
| `aws_lambda_function` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_lambda_function_url` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_launch_configuration` | yes | yes | no | yes | yes | 9 | yes | no | no | yes | yes |
| `aws_launch_template` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_lb` | yes | yes | no | yes | yes | 5 | yes | yes | yes | yes | yes |
| `aws_lb_listener` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_lb_listener_certificate` | yes | yes | no | yes | yes | 0 | yes | no | no | yes | yes |
| `aws_lb_listener_rule` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_lb_target_group` | yes | yes | no | yes | yes | 13 | yes | no | no | yes | yes |
| `aws_lb_target_group_attachment` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_msk_cluster` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_msk_configuration` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_msk_serverless_cluster` | yes | yes | no | yes | yes | 0 | yes | no | no | yes | yes |
| `aws_nat_gateway` | yes | yes | no | yes | yes | 4 | yes | yes | yes | yes | yes |
| `aws_neptune_cluster` | yes | yes | no | yes | yes | 13 | yes | no | no | yes | yes |
| `aws_neptune_cluster_instance` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_network_acl` | yes | yes | no | yes | yes | 2 | yes | yes | yes | yes | yes |
| `aws_network_interface` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_networkfirewall_firewall` | yes | yes | no | yes | yes | 4 | yes | yes | yes | yes | yes |
| `aws_networkfirewall_firewall_policy` | yes | yes | no | yes | yes | 4 | yes | yes | yes | yes | yes |
| `aws_networkfirewall_rule_group` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_opensearch_domain` | yes | yes | no | yes | yes | 17 | yes | no | no | yes | yes |
| `aws_opensearch_outbound_connection` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_placement_group` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_ram_principal_association` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_ram_resource_association` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_ram_resource_share` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_rds_cluster` | yes | yes | yes | yes | yes | 13 | yes | no | yes | yes | yes |
| `aws_rds_cluster_endpoint` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_rds_cluster_instance` | yes | yes | no | yes | yes | 6 | yes | yes | yes | yes | yes |
| `aws_rds_cluster_parameter_group` | yes | yes | no | yes | yes | 2 | yes | yes | yes | yes | yes |
| `aws_rds_cluster_role_association` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_rds_global_cluster` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_redshift_cluster` | yes | yes | no | yes | yes | 13 | yes | no | no | yes | yes |
| `aws_route53_delegation_set` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_route53_health_check` | yes | yes | no | yes | yes | 6 | yes | no | no | yes | yes |
| `aws_route53_query_log` | yes | yes | no | yes | yes | 0 | yes | no | no | yes | yes |
| `aws_route53_record` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_route53_resolver_endpoint` | yes | yes | no | yes | yes | 7 | yes | no | no | yes | yes |
| `aws_route53_resolver_firewall_rule_group` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_route53_resolver_firewall_rule_group_association` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_route53_resolver_query_log_config` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_route53_resolver_query_log_config_association` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_route53_resolver_rule` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_route53_resolver_rule_association` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_route53_zone` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_route_table` | yes | yes | no | yes | yes | 2 | yes | yes | yes | yes | yes |
| `aws_route_table_association` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_s3_access_point` | yes | yes | no | yes | yes | 6 | yes | no | no | yes | yes |
| `aws_s3_bucket` | yes | yes | no | yes | yes | 0 | yes | yes | yes | yes | yes |
| `aws_s3_bucket_cors_configuration` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_s3_bucket_lifecycle_configuration` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_s3_bucket_logging` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_s3_bucket_notification` | yes | yes | no | yes | yes | 5 | yes | no | no | yes | yes |
| `aws_s3_bucket_object_lock_configuration` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_s3_bucket_ownership_controls` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_s3_bucket_policy` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_s3_bucket_public_access_block` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_s3_bucket_replication_configuration` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_s3_bucket_server_side_encryption_configuration` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_s3_bucket_versioning` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_scheduler_schedule` | yes | yes | no | yes | yes | 2 | yes | no | no | yes | yes |
| `aws_scheduler_schedule_group` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_secretsmanager_secret` | yes | yes | no | yes | yes | 3 | yes | yes | yes | yes | yes |
| `aws_security_group` | yes | yes | yes | yes | yes | 3 | yes | yes | yes | yes | yes |
| `aws_sfn_state_machine` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_sns_topic` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_sns_topic_subscription` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_sqs_queue` | yes | yes | no | yes | yes | 9 | yes | no | no | yes | yes |
| `aws_ssm_parameter` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
| `aws_subnet` | yes | yes | yes | yes | yes | 6 | yes | yes | yes | yes | yes |
| `aws_vpc` | yes | yes | yes | yes | yes | 3 | yes | yes | yes | yes | yes |
| `aws_vpc_dhcp_options` | yes | yes | no | yes | yes | 7 | yes | yes | yes | yes | yes |
| `aws_vpc_dhcp_options_association` | yes | yes | no | yes | yes | 0 | yes | no | no | yes | yes |
| `aws_vpc_endpoint` | yes | yes | no | yes | yes | 6 | yes | yes | yes | yes | yes |
| `aws_vpc_endpoint_connection_notification` | yes | yes | no | yes | yes | 1 | yes | no | no | yes | yes |
| `aws_vpc_endpoint_service` | yes | yes | no | yes | yes | 3 | yes | yes | yes | yes | yes |
| `aws_vpc_endpoint_service_allowed_principal` | yes | yes | no | yes | yes | 3 | yes | no | no | no | no |
| `aws_vpc_peering_connection` | yes | yes | no | yes | yes | 1 | yes | yes | yes | yes | yes |
| `aws_vpc_security_group_egress_rule` | yes | yes | no | yes | yes | 6 | yes | no | no | yes | yes |
| `aws_vpc_security_group_ingress_rule` | yes | yes | no | yes | yes | 6 | yes | no | no | yes | yes |
| `aws_vpn_gateway` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_wafv2_ip_set` | yes | yes | no | yes | yes | 3 | yes | no | no | yes | yes |
| `aws_wafv2_web_acl` | yes | yes | no | yes | yes | 4 | yes | no | no | yes | yes |
