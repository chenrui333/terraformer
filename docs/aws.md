
### Use with AWS

Example:

```
 terraformer import aws --resources=vpc,subnet --connect=true --regions=eu-west-1 --profile=prod
 terraformer import aws --resources=vpc,subnet --filter=vpc=vpc_id1:vpc_id2:vpc_id3 --regions=eu-west-1
```

#### Profiles support

AWS configuration including environmental variables, shared credentials file (\~/.aws/credentials), and shared config file (\~/.aws/config) will be loaded by the tool by default. To use a specific profile, you can use the following command:

```
terraformer import aws --resources=vpc,subnet --regions=eu-west-1 --profile=prod
```

AWS discovery requires successful STS `GetCallerIdentity` before discovery and again before publication. The plugin and discovery use a single credential snapshot. Renew expired credentials and rerun; custom endpoint overrides are not supported for verified imports. Keep separate output directories and bucket prefixes per account, principal and region. A renewed session of the same role can reuse its destination. Changing accounts or recreating a role cannot adopt the old inventory.

Existing manifests and plans cannot prove their AWS owner. Back them up independently, regenerate into a new destination and compare identities and plans before switching. Replay uses the saved ownership digest without contacting STS. Treat saved plans as trusted, sensitive inputs, not signed attestations.

You can also provide no regions when importing resources:
```
terraformer import aws --resources=cloudfront --profile=prod
```
In that case set a default region through the environment or selected AWS profile. The resolved region participates in ownership checks.

Examples to import other resources-

 * Security Group-
```
terraformer import aws --resources=sg --regions=us-east-1
```



#### Supported services

Importing a service requires permission to list and describe every resource type
it covers. The import stops if AWS denies a request, throttles it, times out or
fails partway through a list, instead of leaving resources out.

Some types or objects cannot be read in every account or region, such as Glue
development endpoints or prepared statements of an Athena Spark workgroup. If AWS
rejects such a read for another reason than permissions, Terraformer omits only
that type or object and logs its name, the operation and the error code. The
import fails instead when a filter selects that type, for example
`--filter="glue_dev_endpoint=my-endpoint"`.

AWS reports Security Hub organization settings in a member account and a missing
permission the same way. Terraformer skips those settings unless you select
`aws_securityhub_organization_admin_account` or
`aws_securityhub_organization_configuration`.

Terraformer leaves out most objects that AWS is still creating or deleting, or
that failed. The import summary counts them as `not-ready` or `deleted`. Objects
that are not ready make the import incomplete, so rerun it when they are stable.
Children of such objects are not counted. See
[import-outcome.md](import-outcome.md).

For AWS provider gap audits and unsupported-resource skip-list maintenance, see [aws-gap-inventory.md](aws-gap-inventory.md).

#### Permissions for inventory scans

[`terraformer inventory aws`](inventory.md) needs only `sts:GetCallerIdentity` and the read
permissions of the types you select. The guide for each area lists them. A scan
of the types added in 0.22 can use these permissions, all of them read-only:

| Area | Permissions |
| --- | --- |
| Route 53 Resolver | `route53resolver:ListResolverEndpoints`, `ListResolverRules`, `ListResolverRuleAssociations`, `ListResolverQueryLogConfigs`, `ListResolverQueryLogConfigAssociations`, `ListFirewallRuleGroups`, `GetFirewallRuleGroup`, `ListFirewallRuleGroupAssociations` |
| S3 | `s3:ListAllMyBuckets`, `s3:GetBucketNotification`, `s3:GetBucketLogging`, `s3:GetBucketCORS`, `s3:GetBucketObjectLockConfiguration`, `s3:ListAccessPoints`, `s3:GetAccessPoint` |
| RDS and ElastiCache | `rds:DescribeDBClusters`, `rds:DescribeDBInstances`, `rds:DescribeDBProxyEndpoints`, `rds:DescribeEventSubscriptions`, `elasticache:DescribeServerlessCaches`, `elasticache:DescribeUsers`, `elasticache:DescribeUserGroups` |
| Backup | `backup:ListBackupVaults`, `backup:ListBackupPlans`, `backup:GetBackupPlan`, `backup:ListBackupSelections`, `backup:GetBackupSelection` |
| EventBridge | `events:ListArchives`, `scheduler:ListSchedules`, `scheduler:ListScheduleGroups` |
| Application Auto Scaling | `application-autoscaling:DescribeScalableTargets`, `application-autoscaling:DescribeScalingPolicies` |
| CloudFront | `cloudfront:ListOriginRequestPolicies`, `cloudfront:ListResponseHeadersPolicies` |
| IAM | `iam:ListUsers`, `iam:ListGroups`, `iam:ListUserPolicies`, `iam:ListGroupPolicies` |
| Lambda aliases and URLs | `lambda:GetAccountSettings`, in addition to the earlier permissions. Without it these collections stay incomplete. |

*   `accessanalyzer`
    * `aws_accessanalyzer_analyzer`
    * `aws_accessanalyzer_archive_rule`
*   `acm`
    * `aws_acm_certificate`
    * Terraformer imports requested certificates of every key type, including those from a private CA. It skips imported certificates, whose private keys ACM does not return, and certificates managed by CloudFront.
*   `alb` (supports ALB and NLB)
    * `aws_lb`
    * `aws_lb_listener`
    * `aws_lb_listener_rule`
    * `aws_lb_listener_certificate`
    * `aws_lb_target_group`
    * `aws_lb_target_group_attachment`
    * Discovery uses `elasticloadbalancing:DescribeTags` to skip Kubernetes-managed load balancers, rules and target groups, including their target registrations. Controller stack and resource tags, EKS cluster tags and `kubernetes.io/cluster/<name>=owned` indicate ownership. A shared cluster tag alone does not. Untagged external TargetGroupBindings cannot be identified from AWS; exclude their registrations from Terraform management.
    * Listener rules use the rule ARN. The listener owns its default action. Terraformer reports and skips OIDC rules because AWS omits the client secret. Selecting one by exact ID stops the import.
    * Only active load balancers, including those AWS reports as `active_impaired`, and their listeners are imported. The listener owns the default certificate; additional SNI certificates are imported separately. Network Load Balancer subnet mappings retain their fixed addresses.
    * Targets registered by Amazon ECS services or EC2 Auto Scaling groups are skipped, because those services replace them. When a target group has IP or instance targets, discovery also requires `ecs:ListClusters`, `ecs:ListServices` and `ecs:DescribeServices`; instance targets outside ECS also require `autoscaling:DescribeAutoScalingGroups`. A filter for another load balancer type, such as `--filter="aws_lb='<arn>'"`, skips target attachments and these reads.
*   `api_gateway`
    * `aws_api_gateway_account`
    * `aws_api_gateway_authorizer`
    * `aws_api_gateway_api_key`
    * `aws_api_gateway_base_path_mapping`
    * `aws_api_gateway_client_certificate`
    * `aws_api_gateway_documentation_part`
    * `aws_api_gateway_documentation_version`
    * `aws_api_gateway_gateway_response`
    * `aws_api_gateway_integration`
    * `aws_api_gateway_integration_response`
    * `aws_api_gateway_method`
    * `aws_api_gateway_method_response`
    * `aws_api_gateway_model`
    * `aws_api_gateway_resource`
    * `aws_api_gateway_rest_api`
    * `aws_api_gateway_request_validator`
    * `aws_api_gateway_stage`
    * `aws_api_gateway_usage_plan`
    * `aws_api_gateway_usage_plan_key`
    * `aws_api_gateway_vpc_link`
    * Any failed read stops the import. Use typed filters to read only the selected types; a REST API filter also limits the methods, stages and other children to that API. For example, `--filter='Type=api_gateway_stage;Name=rest_api_id;Value=abc123'` needs no access to usage plans, API keys or domain names.
    * API key values are not written to configuration, state or saved plans. Terraform and OpenTofu read them again on refresh, so protect any state you save afterwards.
    * Stages and integrations are skipped, with a log message, when a stage variable or literal request parameter looks like a credential. Mapping templates are not inspected; review them before sharing output.
    * Usage plans, API keys and VPC links that share a name include their ID in the Terraform address.
*   `api_gatewayv2`
    * `aws_apigatewayv2_api`
    * `aws_apigatewayv2_api_mapping`
    * `aws_apigatewayv2_authorizer`
    * `aws_apigatewayv2_deployment`
    * `aws_apigatewayv2_domain_name`
    * `aws_apigatewayv2_integration`
    * `aws_apigatewayv2_integration_response`
    * `aws_apigatewayv2_model`
    * `aws_apigatewayv2_route`
    * `aws_apigatewayv2_route_response`
    * `aws_apigatewayv2_stage`
    * `aws_apigatewayv2_vpc_link`
    * Any failed read stops the import. Typed filters limit discovery to the selected types and, by `api_id`, to one API.
    * Routes, integrations and stages created by quick create belong to API Gateway and cannot be imported. Auto-deploy stages omit `deployment_id`, and their automatic deployments are not imported. The credential rule for `api_gateway` stages and integrations also applies here.
*   `appautoscaling`
    * `aws_appautoscaling_policy`
    * `aws_appautoscaling_target`
    * Filter targets by `service_namespace/resource_id/scalable_dimension`, and policies by the same ID followed by `/policy_name`. To read a single service, use `--filter='Type=appautoscaling_target;Name=service_namespace;Value=ecs'`. Service-linked roles are left for AWS to assign. The alarms of target tracking policies belong to Application Auto Scaling.
*   `appconfig`
    * `aws_appconfig_application`
    * `aws_appconfig_configuration_profile`
    * `aws_appconfig_deployment`
    * `aws_appconfig_deployment_strategy`
    * `aws_appconfig_environment`
    * `aws_appconfig_extension`
    * `aws_appconfig_extension_association`
    * `aws_appconfig_hosted_configuration_version`
    * Hosted configuration content and JSON Schema validators are written in plain text. Terraformer warns about them.
*   `appintegrations`
    * `aws_appintegrations_data_integration`
    * `aws_appintegrations_event_integration`
*   `apprunner`
    * `aws_apprunner_auto_scaling_configuration_version`
    * `aws_apprunner_connection`
    * `aws_apprunner_custom_domain_association`
    * `aws_apprunner_observability_configuration`
    * `aws_apprunner_service`
    * `aws_apprunner_vpc_connector`
    * `aws_apprunner_vpc_ingress_connection`
*   `appstream`
    * `aws_appstream_fleet`
    * `aws_appstream_fleet_stack_association`
    * `aws_appstream_image_builder`
    * `aws_appstream_stack`
    * `aws_appstream_user`
    * `aws_appstream_user_stack_association`
*   `appsync`
    * `aws_appsync_api_cache`
    * `aws_appsync_datasource`
    * `aws_appsync_domain_name`
    * `aws_appsync_domain_name_api_association`
    * `aws_appsync_function`
    * `aws_appsync_graphql_api`
    * `aws_appsync_resolver`
    * `aws_appsync_source_api_association`
    * `aws_appsync_type`
    * API keys are not imported, and are rejected if selected by exact ID, because the ID of a key is the key itself. Terraformer reports how many it skipped for each API.
*   `athena`
    * `aws_athena_capacity_reservation`
    * `aws_athena_data_catalog`
    * `aws_athena_named_query`
    * `aws_athena_prepared_statement`
    * `aws_athena_workgroup`
*   `auto_scaling`
    * `aws_autoscaling_group`
    * `aws_autoscaling_lifecycle_hook`
    * `aws_autoscaling_policy`
    * `aws_autoscaling_schedule`
    * `aws_launch_configuration`
    * `aws_launch_template`
    * Filter hooks, policies and schedules by `group/name`, for example `--filter=autoscaling_schedule=workers/open`. The provider stores the child name as its ID. Groups and children whose names contain `/` cannot form unambiguous child import IDs. Hooks are standalone, not initial hooks on the group. EKS managed node groups own their backing groups, and ECS owns its managed scaling policies.
    * Terraformer skips launch templates created by the EKS node group service role or tagged `karpenter.k8s.aws/ec2nodeclass`. An exact ID cannot override controller ownership: selecting a managed template, group or child stops the import.
    * For ambiguous accelerator counts, Terraformer uses `ec2:DescribeLaunchTemplateVersions` on the exact version it refreshed. It preserves an explicit `max = 0` (no accelerators). It skips templates with an unrestricted accelerator count block or a zero minimum for memory or vCPUs because the provider cannot represent those settings. Selecting one by exact ID stops the import.
    * Load balancer attachments use `load_balancers` and `target_group_arns` when those fields cover every traffic source. Groups with VPC Lattice attachments use `traffic_source` instead.
    * Broad imports skip a child scan when AWS reports an unsupported operation on its first read. Access denials, unsupported operations for explicitly selected children, and later-page failures stop the import.
    * CodeDeploy-managed hooks stay with CodeDeploy. Recurring schedules keep the recurrence, time zone and any future start time. Once the start time has passed, Terraformer omits it from configuration because AWS rejects it on update. One-time schedules keep their start time.
*   `backup`
    * `aws_backup_framework`
    * `aws_backup_global_settings`
    * `aws_backup_logically_air_gapped_vault`
    * `aws_backup_plan`
    * `aws_backup_region_settings`
    * `aws_backup_report_plan`
    * `aws_backup_restore_testing_plan`
    * `aws_backup_restore_testing_selection`
    * `aws_backup_selection`
    * `aws_backup_vault`
    * `aws_backup_vault_lock_configuration`
    * `aws_backup_vault_notifications`
    * `aws_backup_vault_policy`
    * Plans that EFS or an organization policy controls are skipped with their selections. Their IDs have a prefix, such as `aws/efs/`.
    * Vaults that AWS services own, such as `aws/efs/automatic-backup-vault`, are skipped, as are restore access and local vaults. Selecting one of them, or its policy, notifications or lock configuration, by exact ID stops the import.
*   `batch`
    * `aws_batch_compute_environment`
    * `aws_batch_job_definition`
    * `aws_batch_job_queue`
    * `aws_batch_scheduling_policy`
*   `bedrock`
    * `aws_bedrock_guardrail`
    * `aws_bedrock_guardrail_version`
    * `aws_bedrock_inference_profile`
    * `aws_bedrock_model_invocation_logging_configuration`
    * `aws_bedrock_provisioned_model_throughput`
*   `bedrockagent`
    * `aws_bedrockagent_agent`
    * `aws_bedrockagent_agent_action_group`
    * `aws_bedrockagent_agent_alias`
    * `aws_bedrockagent_agent_collaborator`
    * `aws_bedrockagent_agent_knowledge_base_association`
    * `aws_bedrockagent_data_source`
    * `aws_bedrockagent_flow`
    * `aws_bedrockagent_knowledge_base`
    * `aws_bedrockagent_prompt`
*   `budgets`
    * `aws_budgets_budget`
*   `chatbot`
    * `aws_chatbot_slack_channel_configuration`
*   `chime`
    * `aws_chime_voice_connector`
    * `aws_chime_voice_connector_group`
    * `aws_chime_voice_connector_logging`
    * `aws_chime_voice_connector_origination`
    * `aws_chime_voice_connector_streaming`
    * `aws_chime_voice_connector_termination`
*   `chimesdkvoice`
    * `aws_chimesdkvoice_global_settings`
    * `aws_chimesdkvoice_sip_media_application`
    * `aws_chimesdkvoice_sip_rule`
    * [AWS shut down Chime SDK Voice Analytics](https://docs.aws.amazon.com/general/latest/gr/full_shutdown_services.html) on December 15, 2026. Global settings and SIP imports continue without querying voice profile domains. Remove `aws_chimesdkvoice_voice_profile_domain` filters and regenerate affected plans in a fresh directory. Back up and reconcile previous state before applying Terraform.
*   `cloud9`
    * `aws_cloud9_environment_ec2`
    * `aws_cloud9_environment_membership`
    * AWS does not return the required `image_id` and `instance_type` of an `aws_cloud9_environment_ec2`. Add both to the generated configuration before planning; each forces replacement if it differs from the original.
*   `cloudformation`
    * `aws_cloudformation_stack`
    * `aws_cloudformation_stack_set`
    * `aws_cloudformation_stack_set_instance`
    * `stack_set_name` of an instance contains the stack set ID. Changing it to the short name replaces the instance.
*   `cloudfront`
    * `aws_cloudfront_anycast_ip_list`
    * `aws_cloudfront_cache_policy`
    * `aws_cloudfront_connection_group`
    * `aws_cloudfront_continuous_deployment_policy`
    * `aws_cloudfront_distribution`
    * `aws_cloudfront_field_level_encryption_config`
    * `aws_cloudfront_field_level_encryption_profile`
    * `aws_cloudfront_function`
    * `aws_cloudfront_key_group`
    * `aws_cloudfront_key_value_store`
    * `aws_cloudfront_monitoring_subscription`
    * `aws_cloudfront_origin_access_control`
    * `aws_cloudfront_origin_access_identity`
    * `aws_cloudfront_origin_request_policy`
    * `aws_cloudfront_public_key`
    * `aws_cloudfront_realtime_log_config`
    * `aws_cloudfront_response_headers_policy`
    * `aws_cloudfront_vpc_origin`
    * Distributions that are still deploying are skipped with a message, along with their monitoring subscriptions in unfiltered scans. Rerun after the deployment completes.
    * Distributions with an origin custom header are skipped with a message, or rejected if selected by exact ID. The header value is often a secret shared with the origin, and AWS returns it in plain text. Write the configuration yourself and pass the value in a sensitive variable. `terraform import` still stores the value in state.
    * Use typed filters to limit discovery to selected families, e.g. `--filter='Type=cloudfront_connection_group;Name=id;Value=CGROUP123EXAMPLE'`. Monitoring subscription IDs are distribution IDs; key value store import IDs are names, not refreshed UUIDs.
    * With AWS provider 6.75.0, Terraformer imports deployed standard IPv4 Anycast lists (3 or 21 addresses, no IPAM) and deployed non-default connection groups without viewer fallback. Distribution discovery includes only deployed, non-tenant distributions. Only custom cache, origin request and response headers policies are imported.
    * Unfiltered discovery skips families that CloudFront does not offer to the account. Selecting a type explicitly requires it. Missing IAM permissions and other discovery failures stop the import.
*   `cloudhsm`
    * `aws_cloudhsm_v2_cluster`
    * `aws_cloudhsm_v2_hsm`
*   `cloudtrail`
    * `aws_cloudtrail`
    * `aws_cloudtrail_event_data_store`
*   `cloudwatch`
    * `aws_cloudwatch_dashboard`
    * `aws_cloudwatch_event_api_destination`
    * `aws_cloudwatch_event_archive`
    * `aws_cloudwatch_event_bus`
    * `aws_cloudwatch_event_bus_policy`
    * `aws_cloudwatch_event_rule`
    * `aws_cloudwatch_event_target`
    * `aws_cloudwatch_composite_alarm`
    * `aws_cloudwatch_metric_alarm`
    * Metric alarms that a target-tracking scaling policy creates and rewrites are skipped.
    * Dashboards are global. When you import several regions, select `aws_cloudwatch_dashboard` in only one of them to avoid duplicate ownership.
    * CloudWatch type filters select only the requested resource types. For example, `--filter=aws_cloudwatch_dashboard=operations` does not read alarms or EventBridge.
    * EventBridge discovery stops the import if any bus, rule, target, archive or API destination cannot be read. Rules managed by AWS services, and their targets, are skipped.
    * Targets whose HTTP headers, query or path parameters look like credentials are skipped and logged by ID, as are API destinations with a possible credential in the endpoint. Other target input is imported as is: review it before sharing output.
    * Rule IDs are `rule` on the default bus and `bus/rule` elsewhere. Target IDs append `/target_id`, e.g. `--filter='Type=cloudwatch_event_target;Name=id;Value=orders/daily/queue'`.
*   `codebuild`
    * `aws_codebuild_project`
*   `codecommit`
    * `aws_codecommit_approval_rule_template`
    * `aws_codecommit_repository`
*   `codedeploy`
    * `aws_codedeploy_app`
*   `codepipeline`
    * `aws_codepipeline`
    * `aws_codepipeline_webhook`
    * GitHub webhooks are skipped, or rejected if selected by exact ID. AWS redacts their secret token, and Terraform would replace the real token with the redacted text.
*   `cognito`
    * `aws_cognito_identity_pool`
    * `aws_cognito_identity_pool_roles_attachment`
    * `aws_cognito_identity_provider`
    * `aws_cognito_resource_server`
    * `aws_cognito_user_group`
    * `aws_cognito_user_pool`
    * `aws_cognito_user_pool_client`
    * `aws_cognito_user_pool_domain`
    * Only SAML identity providers are imported. Other types are skipped with a message, or rejected if selected by exact ID, because their required `provider_details` contain a client secret or private key.
    * Note: `aws_cognito_user_pool_client` ID filters may use `<user_pool_id>/<client_id>`, such as `Type=cognito_user_pool_client;Name=id;Value=us-east-1_abc/client123`. Generated state stores `client123` as the resource ID and keeps `user_pool_id` separately, matching the provider read path in [providers/aws/cognito.go](../providers/aws/cognito.go).
*   `comprehend`
    * `aws_comprehend_document_classifier`
    * `aws_comprehend_entity_recognizer`
*   `connect`
    * `aws_connect_hours_of_operation`
    * `aws_connect_instance`
    * `aws_connect_instance_storage_config`
    * `aws_connect_lambda_function_association`
    * `aws_connect_phone_number`
    * `aws_connect_queue`
    * `aws_connect_quick_connect`
    * `aws_connect_routing_profile`
    * `aws_connect_security_profile`
    * `aws_connect_user`
    * `aws_connect_user_hierarchy_group`
    * `aws_connect_user_hierarchy_structure`
*   `config`
    * `aws_config_aggregate_authorization`
    * `aws_config_config_rule`
    * `aws_config_configuration_aggregator`
    * `aws_config_configuration_recorder`
    * `aws_config_configuration_recorder_status`
    * `aws_config_delivery_channel`
    * `aws_config_organization_custom_policy_rule`
    * `aws_config_organization_custom_rule`
    * `aws_config_organization_managed_rule`
    * `aws_config_remediation_configuration`
    * `aws_config_retention_configuration`
*   `customer_gateway`
    * `aws_customer_gateway`
*   `customerprofiles`
    * `aws_customerprofiles_domain`
*   `datapipeline`
    * `aws_datapipeline_pipeline`
    * `aws_datapipeline_pipeline_definition`
*   `devicefarm`
    * `aws_devicefarm_device_pool`
    * `aws_devicefarm_instance_profile`
    * `aws_devicefarm_network_profile`
    * `aws_devicefarm_project`
    * `aws_devicefarm_test_grid_project`
    * `aws_devicefarm_upload`
*   `detective`
    * `aws_detective_graph`
    * `aws_detective_member`
    * `aws_detective_organization_admin_account`
*   `dms`
    * `aws_dms_certificate`
    * `aws_dms_endpoint`
    * `aws_dms_event_subscription`
    * `aws_dms_replication_config`
    * `aws_dms_replication_instance`
    * `aws_dms_replication_subnet_group`
    * `aws_dms_replication_task`
    * `aws_dms_s3_endpoint`
    * DMS instances, endpoints and tasks use their identifiers, not their ARNs, as import IDs. Tasks retain references to the instance and endpoint ARNs. DMS-managed read-only endpoints and subnet groups are skipped. Prefer Secrets Manager references or IAM roles: DMS does not return connection passwords. Kafka endpoints with a client key password are skipped, or rejected if selected by exact ID.
    * Use `--filter=dms_endpoint=orders` to discover one endpoint without listing tasks, instances or other DMS resource types. Combine it with `--filter=dms_s3_endpoint=archive` to select both endpoint kinds.
    * Certificates with an Oracle wallet or a private key are skipped, or rejected if selected by exact ID.
*   `docdb`
    * `aws_docdb_cluster`
    * `aws_docdb_cluster_instance`
    * `aws_docdb_cluster_parameter_group`
    * `aws_docdb_event_subscription`
    * `aws_docdb_subnet_group`
    * Clusters, instances and parameter groups of other engines are left out. Subnet groups are imported if a DocumentDB cluster uses them, and event subscriptions if they name only DocumentDB clusters or instances. `rds` imports all others, except those of `neptune`.
*   `dx`
    * `aws_dx_connection`
    * `aws_dx_gateway`
    * `aws_dx_gateway_association`
    * `aws_dx_lag`
    * `aws_dx_private_virtual_interface`
    * `aws_dx_public_virtual_interface`
    * `aws_dx_transit_virtual_interface`
    * The BGP authentication keys of virtual interfaces are left out of generated configuration and state. A later Terraform refresh still reads them into state, so protect it.
*   `dynamodb`
    * `aws_dynamodb_contributor_insights`
    * `aws_dynamodb_global_table`
    * `aws_dynamodb_kinesis_streaming_destination`
    * `aws_dynamodb_resource_policy`
    * `aws_dynamodb_table`
    * `aws_dynamodb_table_export`
    * Any failed read stops the import. Typed filters limit discovery to the selected types.
    * Table import also needs `application-autoscaling:DescribeScalableTargets` when a table has provisioned capacity. Generated tables omit read or write capacity that Application Auto Scaling changes; import the scaling itself with `appautoscaling`. Index capacity cannot be omitted, so add `global_secondary_index` to `ignore_changes` for tables with autoscaled indexes.
    * Warm throughput is omitted because DynamoDB raises it with traffic. Set `warm_throughput` manually to keep a pre-warmed minimum.
    * Every replica of a global table is a table in its own Region and lists the others. Import a global table from only one Region so that a single configuration owns its replicas.
*   `ebs`
    * `aws_ebs_default_kms_key`
    * `aws_ebs_encryption_by_default`
    * `aws_ebs_fast_snapshot_restore`
    * `aws_ebs_snapshot`
    * `aws_ebs_volume`
    * `aws_volume_attachment`
*   `ec2`
    * `aws_ec2_capacity_reservation`
    * `aws_ec2_fleet`
      * EC2 does not list `instant` fleets, so they are not imported. Fleets with an image or placement override cannot be read by the provider. Fleets with a capacity-optimized Spot strategy would be replaced by it. Both count as unsupported.
    * `aws_ec2_host`
    * `aws_ec2_instance_connect_endpoint`
    * `aws_ec2_network_insights_path`
    * `aws_ec2_traffic_mirror_filter`
    * `aws_ec2_traffic_mirror_filter_rule`
    * `aws_ec2_traffic_mirror_session`
    * `aws_ec2_traffic_mirror_target`
    * `aws_placement_group`
*   `ec2_instance`
    * `aws_instance`
      * An instance keeps `primary_network_interface` if its first interface was created separately and has source/destination checking on. Otherwise the configuration has the subnet, security groups and addresses instead, because the provider does not accept both.
      * If the configuration keeps `primary_network_interface`, the subnet, security groups and addresses belong to an `aws_network_interface`. Import it with `--resources=eni`.
      * Some arguments are left out on purpose. See [Arguments that would replace a healthy resource](#arguments-that-would-replace-a-healthy-resource).
      * An instance whose launch template version was deleted counts as unsupported. The provider would compare it with the default version and replace it.
      * The provider does not read an Elastic Fabric Adapter or additional interfaces. The import log names the instances that have them. A rebuilt instance would not get them back.
*   `ecr`
    * `aws_ecr_account_setting`
    * `aws_ecr_lifecycle_policy`
    * `aws_ecr_pull_through_cache_rule`
    * `aws_ecr_registry_policy`
    * `aws_ecr_registry_scanning_configuration`
    * `aws_ecr_replication_configuration`
    * `aws_ecr_repository`
    * `aws_ecr_repository_creation_template`
    * `aws_ecr_repository_policy`
    * Use the full repository name, including the path, for all three repository resources. For example, `--filter=ecr_lifecycle_policy=team/worker` reads only that repository and its lifecycle policy. To import the repository and its access policy as well, add `--filter=ecr_repository=team/worker --filter=ecr_repository_policy=team/worker`. The policies reference the repository when imported together.
*   `ecrpublic`
    * `aws_ecrpublic_repository`
    * `aws_ecrpublic_repository_policy`
*   `ecs`
    * `aws_ecs_capacity_provider`
    * `aws_ecs_cluster`
    * `aws_ecs_cluster_capacity_providers`
    * `aws_ecs_daemon`
    * `aws_ecs_service`
    * `aws_ecs_task_definition`
    * `aws_ecs_task_set`
    * Only steady `PRIMARY` or `ACTIVE` task sets of `EXTERNAL` services are imported. ECS and CodeDeploy manage their own task sets. Filter by `--filter='Type=ecs_task_set;Name=id;Value=task-set-id,service,cluster'`. Generated references target only an imported service in the same cluster and an exact matching task definition revision; older deployed revisions stay pinned.
    * Note: Daemons require AWS provider 6.50.0 or later. Terraformer imports active daemons with one current revision and its capacity providers, not deployment history or daemon task definitions. Restore the optional write-only `deployment_configuration` manually. To select a daemon directly, use `--filter="Type=ecs_daemon;Name=id;Value='arn:aws:ecs:us-east-1:123456789012:daemon/my-cluster/my-daemon'"`.
    * Note: ECS typed filters select only the named resource types. Task definitions use the latest active revision in each family. Service and task set addresses with underscores in their component names now use length prefixes to avoid collisions.
*   `efs`
    * `aws_efs_access_point`
    * `aws_efs_backup_policy`
    * `aws_efs_file_system`
    * `aws_efs_file_system_policy`
    * `aws_efs_mount_target`
    * `aws_efs_replication_configuration`
    * EFS controls the overwrite protection of a replica, so Terraformer omits `protection` for it.
*   `eip`
    * `aws_eip`
    * Addresses managed by an AWS service are skipped. A NAT gateway or load balancer owns the association of its addresses.
*   `eks`
    * `aws_eks_access_entry`
    * `aws_eks_access_policy_association`
    * `aws_eks_addon`
    * `aws_eks_cluster`
    * `aws_eks_fargate_profile`
    * `aws_eks_identity_provider_config`
    * `aws_eks_node_group`
    * `aws_eks_pod_identity_association`

    EKS imports active Fargate profiles and cluster OIDC configurations, and
    managed node groups that are active, updating or degraded. A filter for a
    cluster that doesn't exist in one of the requested regions selects nothing
    there. If Fargate profiles, add-ons or other children of two clusters would
    share an address, each address gains a digest of its ID. Node group addresses now include the cluster name and its
    length so two clusters can use the same group name. Review address changes
    before replacing an earlier import. IAM roles and IAM OIDC providers remain
    separate IAM resources. Add-on-owned pod identities stay inline on the
    add-on; matching managed node and Fargate roles are not also imported as
    independent access entries when those workloads are discovered.

    With connections enabled, node groups can reference imported subnets,
    remote-access security groups and launch templates by ID. Role and
    principal ARNs link to IAM resources in the same import scope. Omit
    `--regions` to use the SDK region and keep IAM and EKS together; explicit
    regions put global IAM in a separate scope and leave ARNs literal.
    Access policies reference the matching entry for that cluster and principal.

    To import only selected children, quote the entire composite ID inside the
    filter. The CLI needs CSV quoting for the comma in a pod identity ID:

    ```sh
    terraformer import aws --resources=eks --regions=us-west-2 \
      --filter="eks_node_group='prod:workers'" \
      --filter='"eks_pod_identity_association=prod,a-1v95i5dqqiylbo3ud"'
    ```

    Use `cluster:config` for OIDC, `cluster:profile` for Fargate,
    `cluster:principal-arn` for access entries and
    `cluster#principal-arn#policy-arn` for access policy associations.
    Principal paths containing `#` cannot be represented in the policy
    association import ID. Child-only imports retain literal cluster names
    and principal ARNs when the corresponding parents are absent.

*   `elasticache`
    * `aws_elasticache_cluster`
    * `aws_elasticache_global_replication_group`
    * `aws_elasticache_parameter_group`
    * `aws_elasticache_replication_group`
    * `aws_elasticache_serverless_cache`
    * `aws_elasticache_subnet_group`
    * `aws_elasticache_user`
    * `aws_elasticache_user_group`
    * Replication group members are managed by their group and are not imported as clusters. The account's built-in `default` user is skipped. Passwords and auth tokens are never returned by AWS: add them to password-authenticated users and token-protected groups before recreating them.
    * Requires permission to list global replication groups, serverless caches, users and user groups. Denied discovery stops the import.
    * Import the primary region to manage a global datastore. Terraformer reports and skips datastores without a stable local primary, or stops if selected by exact ID. It uses the full global replication group ID for state and the suffix for configuration. Only available serverless caches are imported.
*   `elastic_beanstalk`
    * `aws_elastic_beanstalk_application`
    * `aws_elastic_beanstalk_environment`
*   `elb`
    * `aws_elb`
*   `emr`
    * `aws_emr_cluster`
    * `aws_emr_security_configuration`
    * Only starting, bootstrapping, running and waiting clusters are imported.
*   `eni`
    * `aws_network_interface`
    * Interfaces that an AWS service manages are skipped.
*   `es`
    * `aws_elasticsearch_domain`
    * Only domains running an Elasticsearch engine are imported. Use `opensearch` for OpenSearch engines.
*   `firehose`
    * `aws_kinesis_firehose_delivery_stream`
    * Streams with a Splunk HEC token are skipped, or rejected if selected by exact ID, because AWS returns the token in plain text. Streams that read the token from Secrets Manager are imported.
*   `globalaccelerator`
    * `aws_globalaccelerator_accelerator`
    * `aws_globalaccelerator_cross_account_attachment`
    * `aws_globalaccelerator_custom_routing_accelerator`
    * `aws_globalaccelerator_custom_routing_endpoint_group`
    * `aws_globalaccelerator_custom_routing_listener`
    * `aws_globalaccelerator_endpoint_group`
    * `aws_globalaccelerator_listener`
*   `glue`
    * `aws_glue_catalog_database`
    * `aws_glue_catalog_table`
    * `aws_glue_catalog_table_optimizer`
    * `aws_glue_classifier`
    * `aws_glue_connection`
    * `aws_glue_crawler`
    * `aws_glue_data_catalog_encryption_settings`
    * `aws_glue_data_quality_ruleset`
    * `aws_glue_dev_endpoint`
    * `aws_glue_job`
    * `aws_glue_ml_transform`
    * `aws_glue_partition_index`
    * `aws_glue_registry`
    * `aws_glue_resource_policy`
    * `aws_glue_schema`
    * `aws_glue_security_configuration`
    * `aws_glue_trigger`
    * `aws_glue_user_defined_function`
    * `aws_glue_workflow`
*   `guardduty`
    * `aws_guardduty_detector`
    * `aws_guardduty_filter`
    * `aws_guardduty_ipset`
    * `aws_guardduty_malware_protection_plan`
    * `aws_guardduty_member`
    * `aws_guardduty_organization_admin_account`
    * `aws_guardduty_organization_configuration`
    * `aws_guardduty_publishing_destination`
    * `aws_guardduty_threatintelset`
*   `iam`
    * `aws_iam_access_key`
    * `aws_iam_account_alias`
    * `aws_iam_account_password_policy`
    * `aws_iam_group`
    * `aws_iam_group_policy`
    * `aws_iam_group_policy_attachment`
    * `aws_iam_instance_profile`
    * `aws_iam_openid_connect_provider`
    * IAM roles for service accounts (IRSA) retain their issuer, audience and subject conditions. Roles depend on imported OIDC providers named as federated principals in their trust policy.
    * `aws_iam_policy`
    * `aws_iam_role`
    * `aws_iam_role_policy`
    * `aws_iam_role_policy_attachment`
    * `aws_iam_service_linked_role`
    * `aws_iam_saml_provider`
    * `aws_iam_user`
    * `aws_iam_user_group_membership`
    * `aws_iam_user_policy`
    * `aws_iam_user_policy_attachment`
    * Role and user policy attachments keep their existing Terraform addresses unless names collide. When an AWS-managed and customer-managed policy share a name, the AWS-managed policy keeps its address and the other uses a digest of the principal and full policy ARN. For existing state, compare `policy_arn` before migrating: use `terraform state mv` (or `tofu state mv`) only if the old address holds the renamed attachment. Import any missing attachment by `principal-name/policy-arn` and review the plan before applying.
    * IAM type filters select only the requested resource types. For example, `--filter="aws_iam_group_policy_attachment='auditors/arn:aws:iam::123456789012:policy/team/ReadOnly'"` imports the attachment without the group or policy. Keep the inner quotes around IDs containing colons. Global filters still scan all IAM types.
    * Inline policy addresses join the principal and policy names. If two of them would share an address, each gains a digest of its ID; other addresses don't change.
    * Group attachments include both customer-managed and AWS-managed policies. Role policies and attachments are managed by their standalone resources, not also inline on the role.
*   `identitystore`
    * `aws_identitystore_group`
    * `aws_identitystore_group_membership`
    * `aws_identitystore_user`
*   `igw`
    * `aws_internet_gateway`
    * Attached and detached gateways are imported. The gateway of a VPC shared by another account is skipped.
*   `ipam`
    * `aws_vpc_ipam`
    * `aws_vpc_ipam_pool`
    * `aws_vpc_ipam_pool_cidr`
    * `aws_vpc_ipam_resource_discovery`
    * `aws_vpc_ipam_resource_discovery_association`
    * `aws_vpc_ipam_scope`
*   `iot`
    * `aws_iot_thing`
    * `aws_iot_thing_type`
    * `aws_iot_topic_rule`
    * `aws_iot_role_alias`
*   `ivs`
    * `aws_ivs_channel`
    * `aws_ivs_recording_configuration`
*   `ivschat`
    * `aws_ivschat_logging_configuration`
    * `aws_ivschat_room`
*   `kendra`
    * `aws_kendra_data_source`
    * `aws_kendra_experience`
    * `aws_kendra_faq`
    * `aws_kendra_index`
    * `aws_kendra_query_suggestions_block_list`
    * `aws_kendra_thesaurus`
*   `kinesis`
    * `aws_kinesis_resource_policy`
    * `aws_kinesis_stream`
    * `aws_kinesis_stream_consumer`
*   `kms`
    * `aws_kms_key`
    * `aws_kms_alias`
    * `aws_kms_grant`
    * Terraformer discovers enabled and disabled customer-managed keys, and unavailable keys in disconnected custom key stores. KMS reports unavailable keys as not enabled, so review `is_enabled` before applying after the store reconnects. Replicas, keys with imported or pending material, and multi-Region keys that are changing their primary Region are not `aws_kms_key` resources, but their aliases and grants can still be imported. Select specific keys and aliases with `--filter=kms_key=aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee --filter=kms_alias=alias/platform/fixture` to avoid listing grants. A grant filter, such as `--filter="kms_grant='arn:aws:kms:us-east-1:123456789012:key/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee:GRANT_ID'"`, reads only that key. Use the key ARN, as returned by `aws kms list-grants`.
*   `lakeformation`
    * `aws_lakeformation_data_cells_filter`
    * `aws_lakeformation_data_lake_settings`
    * `aws_lakeformation_identity_center_configuration`
    * `aws_lakeformation_lf_tag`
    * `aws_lakeformation_lf_tag_expression`
*   `lambda`
    * `aws_lambda_alias`
    * `aws_lambda_code_signing_config`
    * `aws_lambda_event_source_mapping`
    * `aws_lambda_function`
    * `aws_lambda_function_event_invoke_config`
    * `aws_lambda_function_recursion_config`
    * `aws_lambda_function_url`
    * `aws_lambda_layer_version`
    * `aws_lambda_layer_version_permission`
    * `aws_lambda_permission`
    * `aws_lambda_provisioned_concurrency_config`
    * `aws_lambda_runtime_management_config`
    * Lambda typed filters select the requested resource types without importing their parents or siblings. For example, `--filter='Type=lambda_layer_version_permission;Name=layer_name;Value=utils'` imports only permissions for the `utils` layer. Unfiltered imports also need `lambda:GetLayerVersionPolicy`.
    * Alias addresses join the function and alias names. If two of them would share an address, each gains a digest of its ID; other addresses don't change.
    * Permission IDs remain statement IDs, but generated addresses now include the function and optional qualifier. Regenerate in a separate directory and compare addresses before moving existing state. By default Terraformer reads unqualified policies; add `--filter='Type=lambda_permission;Name=qualifier;Value=prod'` to select an alias or version. Terraformer skips public grants managed by function URLs and grants with unsupported principals or conditions, including event source tokens.
    * Event source mappings must be enabled or disabled, and provisioned concurrency must be ready. To limit mapping discovery, use `--filter="Type=lambda_event_source_mapping;Name=function_name;Value='arn:aws:lambda:us-east-1:123456789012:function:worker:prod'"`.
    * Layer permission IDs are `layer_name,version_number`. The AWS provider reads only the first statement, so Terraformer skips multi-statement policies rather than representing them as a single grant. Supported grants allow `lambda:GetLayerVersion` for one AWS account, everyone, or an AWS organization.
    * To import only reconstructible container functions, use `--filter='Type=lambda_function;Name=package_type;Value=Image'`. Add `--filter='Type=lambda_function;Name=function_name;Value=worker'` to narrow the selection. This mode needs `lambda:ListFunctions`, `lambda:GetFunction` and `lambda:ListVersionsByFunction`. It checks the authored image URI, skips ZIP parents before refresh, and stops without publishing if a selected image is being created or updated, its creation or last update failed, it has environment variables or it cannot be read completely. Idle functions are imported. Child selectors still work independently.
    * When switching from a broad Lambda import, use a new output directory and compare state before migrating. The image selector keeps function addresses and ARN filters, but uses the provider's function name as its state ID. Broad imports are unchanged: review environment values before sharing output, and restore ZIP `filename` or S3 source arguments manually. Lambda's temporary ZIP download URL is not a deployable source.
    * Event invoke configurations retain the full function ARN, including any alias or version qualifier. Regenerate existing imports to pick up qualified configurations.
*   `lexv2models`
    * `aws_lexv2models_bot`
    * `aws_lexv2models_bot_locale`
    * `aws_lexv2models_intent`
    * `aws_lexv2models_slot`
    * `aws_lexv2models_slot_type`
*   `logs`
    * `aws_cloudwatch_log_account_policy`
    * `aws_cloudwatch_log_anomaly_detector`
    * `aws_cloudwatch_log_data_protection_policy`
    * `aws_cloudwatch_log_delivery`
    * `aws_cloudwatch_log_delivery_destination`
    * `aws_cloudwatch_log_delivery_destination_policy`
    * `aws_cloudwatch_log_delivery_source`
    * `aws_cloudwatch_log_destination`
    * `aws_cloudwatch_log_destination_policy`
    * `aws_cloudwatch_log_group`
    * `aws_cloudwatch_log_index_policy`
    * `aws_cloudwatch_log_metric_filter`
    * `aws_cloudwatch_log_resource_policy`
    * `aws_cloudwatch_log_subscription_filter`
    * `aws_cloudwatch_log_transformer`
    * `aws_cloudwatch_query_definition`
    * Discovery errors stop the import. Use type filters to select only the types you can read, for example `--filter=aws_cloudwatch_log_group='/aws/lambda/worker'`.
    * Resource policies include those attached to individual log groups. `AWSLogDeliveryWrite20150319`, which AWS creates and extends for vended logs, is skipped.
*   `media_convert`
    * `aws_media_convert_queue`
*   `media_package`
    * `aws_media_package_channel`
*   `media_packagev2`
    * `aws_media_packagev2_channel_group`
*   `memorydb`
    * `aws_memorydb_acl`
    * `aws_memorydb_cluster`
    * `aws_memorydb_parameter_group`
    * `aws_memorydb_subnet_group`
*   `medialive`
    * `aws_medialive_channel`
    * `aws_medialive_input`
    * `aws_medialive_input_security_group`
    * `aws_medialive_multiplex`
    * `aws_medialive_multiplex_program`
*   `mq`
    * `aws_mq_configuration`
*   `msk`
    * `aws_msk_cluster`
    * `aws_msk_cluster_policy`
    * `aws_msk_configuration`
    * `aws_msk_replicator`
    * `aws_msk_scram_secret_association`
    * `aws_msk_serverless_cluster`
    * `aws_msk_single_scram_secret_association`
    * `aws_msk_vpc_connection`
*   `mwaa`
    * `aws_mwaa_environment`
    * Environments with a credential in `airflow_configuration_options`, such as an SMTP password or a connection URL with one, are skipped, or rejected if selected by exact ID. Other options are written in plain text, and Terraformer warns about them.
*   `nacl`
    * `aws_default_network_acl`
    * `aws_network_acl`
    * Rules and subnet associations are imported inline. Network ACLs of shared VPCs belong to the owner account and are skipped.
*   `nat`
    * `aws_nat_gateway`
    * Failed gateways are skipped because EC2 deletes them.
*   `neptune`
    * `aws_neptune_cluster`
    * `aws_neptune_cluster_endpoint`
    * `aws_neptune_cluster_instance`
    * `aws_neptune_cluster_parameter_group`
    * `aws_neptune_event_subscription`
    * `aws_neptune_parameter_group`
    * `aws_neptune_subnet_group`
    * Clusters, instances, endpoints and parameter groups of other engines are left out. Subnet groups are imported if a Neptune cluster uses them, except `default`, and event subscriptions if they name only Neptune clusters or instances. `rds` imports all others, except those of `docdb`.
*   `networkfirewall`
    * `aws_networkfirewall_firewall`
    * `aws_networkfirewall_firewall_policy`
    * `aws_networkfirewall_rule_group`
    * Imports ready regional firewalls and active policies and rule groups owned by the caller's account. Excludes AWS-managed rule groups and internet gateway firewalls. Discovery needs `sts:GetCallerIdentity` and the corresponding Network Firewall list and describe permissions. Filter by full ARN, for example `--filter="aws_networkfirewall_firewall='arn:aws:network-firewall:us-west-2:123456789012:firewall/edge'"`, to describe one resource without listing its siblings.
    * Firewalls and policies with [Firewall Manager's reserved names](https://docs.aws.amazon.com/waf/latest/developerguide/fms-manage-network-firewall.html) stay with Firewall Manager. Terraformer reports and skips them, or stops if selected by exact ARN.
*   `networkmanager` (imported once per run through a single effective regional control-plane endpoint; resources are not duplicated per requested region)
    * `aws_networkmanager_connection`
    * `aws_networkmanager_device`
    * `aws_networkmanager_global_network`
    * `aws_networkmanager_link`
    * `aws_networkmanager_site`
*   `notifications`
    * `aws_notifications_channel_association`
    * `aws_notifications_event_rule`
    * `aws_notifications_notification_configuration`
    * `aws_notifications_notification_hub`
*   `notificationscontacts`
    * `aws_notificationscontacts_email_contact`
*   `organization`
    * `aws_organizations_account`
    * `aws_organizations_organization`
    * `aws_organizations_organizational_unit`
    * `aws_organizations_policy`
    * `aws_organizations_policy_attachment`
    * Run this from the management account or a delegated administrator. The organization is imported once, with its `o-` ID. Closed accounts and AWS-managed policies are skipped. Attachments of those policies are imported.
    * Earlier releases wrote one `aws_organizations_organization` for each account. [Recover that state](#recover-organization-state) before you apply anything.
*   `opensearch`
    * `aws_opensearch_domain`
    * `aws_opensearch_domain_policy`
    * `aws_opensearch_domain_saml_options`
    * `aws_opensearch_inbound_connection_accepter`
    * `aws_opensearch_outbound_connection`
    * `aws_opensearch_package_association`
    * `aws_opensearch_vpc_endpoint`
    * Access policies are imported as `aws_opensearch_domain_policy`. If a filter excludes that resource, the domain keeps its policy inline. Restore the write-only `master_user_options` manually before recreating a domain with fine-grained access control.
    * Requires permission to describe each selected domain and to list VPC endpoints, package associations and connections. Denied discovery stops the import.
*   `opensearchserverless`
    * `aws_opensearchserverless_access_policy`
    * `aws_opensearchserverless_collection`
    * `aws_opensearchserverless_lifecycle_policy`
    * `aws_opensearchserverless_security_config`
    * `aws_opensearchserverless_security_policy`
    * `aws_opensearchserverless_vpc_endpoint`
*   `pinpointsmsvoicev2`
    * `aws_pinpointsmsvoicev2_configuration_set`
    * `aws_pinpointsmsvoicev2_opt_out_list`
    * `aws_pinpointsmsvoicev2_phone_number`
*   `pipes`
    * `aws_pipes_pipe`
    * Pipes whose HTTP headers or query parameters look like credentials are skipped and logged by name.
*   `quicksight`
    * `aws_quicksight_folder`
    * `aws_quicksight_folder_membership`
    * `aws_quicksight_group`
    * `aws_quicksight_group_membership`
    * `aws_quicksight_namespace`
    * `aws_quicksight_vpc_connection`
*   `ram`
    * `aws_ram_resource_share`
    * `aws_ram_resource_association`
    * `aws_ram_principal_association`
    * Only active, standard shares owned by the caller and associated local resources or account, organization, OU and IAM principals. Excludes policy-created shares, invitations, service principals and source associations. Filter relationships by `resource_share_arn` or by `share-arn,entity` ID.
*   `rds`
    * `aws_db_instance`
    * `aws_db_instance_role_association`
    * `aws_db_proxy`
    * `aws_db_proxy_default_target_group`
    * `aws_db_proxy_endpoint`
    * `aws_db_proxy_target`
    * Proxy targets represent registrations, not individual members of a tracked cluster. Custom proxy endpoints use `proxy-name/endpoint-name`; Terraformer skips default endpoints and endpoints being created or deleted.
    * `aws_db_cluster_snapshot`
    * `aws_db_parameter_group`
    * `aws_db_snapshot`
    * `aws_db_subnet_group`
    * `aws_db_option_group`
    * `aws_db_event_subscription`
    * `aws_rds_cluster`
    * `aws_rds_cluster_endpoint`
    * `aws_rds_cluster_instance`
    * `aws_rds_cluster_parameter_group`
    * `aws_rds_cluster_role_association`
    * `aws_rds_global_cluster`
    * Aurora members are imported as `aws_rds_cluster_instance`. Members of Multi-AZ DB clusters belong to the cluster and are skipped, as are DocumentDB and Neptune objects, which the RDS API also lists; use `docdb` and `neptune` for those.
    * Generated instances and clusters keep `skip_final_snapshot = false`, so set `final_snapshot_identifier` before destroying them. Master passwords are never exported; RDS-managed passwords set `manage_master_user_password`.
    * Import a global database from its writer region. Terraformer reports and skips clusters without a stable local writer or undergoing failover, or stops if selected by exact ID. Available custom `READER` and `ANY` endpoints retain their static or excluded members.
    * Role associations use `database-identifier,role-arn`. An instance role requires a feature name. Cluster roles stay inline when any association is pending or a role ARN contains a comma that the cluster importer cannot parse.
    * Only snapshots you created are imported. RDS and AWS Backup manage the lifecycle of their own snapshots.
    * Option groups with a masked setting, such as an agent registration password, are skipped with a log message because AWS does not return the value.
    * Proxy targets include registered instances and clusters, not the members RDS adds for a tracked cluster.
    * Event subscriptions are identified by name. Earlier releases used the account number, so regenerate them and compare addresses before replacing existing output.
*   `redshift`
    * `aws_redshift_cluster`
    * `aws_redshift_event_subscription`
    * `aws_redshift_parameter_group`
    * `aws_redshift_snapshot_schedule`
    * `aws_redshift_snapshot_schedule_association`
    * `aws_redshift_subnet_group`
*   `redshiftserverless`
    * `aws_redshiftserverless_custom_domain_association`
    * `aws_redshiftserverless_endpoint_access`
    * `aws_redshiftserverless_namespace`
    * `aws_redshiftserverless_resource_policy`
    * `aws_redshiftserverless_snapshot`
    * `aws_redshiftserverless_usage_limit`
    * `aws_redshiftserverless_workgroup`
*   `rekognition`
    * `aws_rekognition_collection`
    * `aws_rekognition_project`
    * `aws_rekognition_stream_processor`
*   `resourcegroups`
    * `aws_resourcegroups_group`
*   `route53`
    * `aws_route53_zone`
    * `aws_route53_record`
    * `aws_route53_health_check`
    * `aws_route53_query_log`
    * `aws_route53_delegation_set`
    * `aws_route53_key_signing_key`
    * `aws_route53_hosted_zone_dnssec`
    * Requires `route53:GetDNSSEC`, `route53:ListQueryLoggingConfigs` and `route53:ListReusableDelegationSets`. A denied or failed read stops the import instead of omitting those resources. DNSSEC is not read for private zones, which cannot be signed.
*   `route53_resolver`
    * `aws_route53_resolver_config`
    * `aws_route53_resolver_dnssec_config`
    * `aws_route53_resolver_endpoint`
    * `aws_route53_resolver_firewall_config`
    * `aws_route53_resolver_firewall_domain_list`
    * `aws_route53_resolver_firewall_rule`
    * `aws_route53_resolver_firewall_rule_group`
    * `aws_route53_resolver_firewall_rule_group_association`
    * `aws_route53_resolver_query_log_config`
    * `aws_route53_resolver_query_log_config_association`
    * `aws_route53_resolver_rule`
    * `aws_route53_resolver_rule_association`
*   `route_table`
    * `aws_route_table`
    * `aws_route_table_association` (explicit subnet or gateway associations only)
    * Only route tables owned by the current account are imported. A participant in a shared VPC cannot manage the VPC owner's tables.
    * New imports omit `aws_main_route_table_association`: AWS does not return the original main route table needed to undo a replacement. Saved plans containing it are rejected. Regenerate into a separate directory. Back up existing state and remove any previously generated main association from Terraform management **without destroying it** before adopting the new configuration.
*   `s3`
    * `aws_s3_bucket`
    * `aws_s3_bucket_accelerate_configuration`
    * `aws_s3_bucket_acl`
    * `aws_s3_bucket_analytics_configuration`
    * `aws_s3_bucket_cors_configuration`
    * `aws_s3_bucket_intelligent_tiering_configuration`
    * `aws_s3_bucket_inventory`
    * `aws_s3_bucket_lifecycle_configuration`
    * `aws_s3_bucket_logging`
    * `aws_s3_bucket_metric`
    * `aws_s3_bucket_notification`
    * `aws_s3_bucket_object_lock_configuration`
    * `aws_s3_bucket_ownership_controls`
    * `aws_s3_bucket_policy`
    * `aws_s3_bucket_public_access_block`
    * `aws_s3_bucket_replication_configuration`
    * `aws_s3_bucket_request_payment_configuration`
    * `aws_s3_bucket_server_side_encryption_configuration`
    * `aws_s3_bucket_versioning`
    * `aws_s3_bucket_website_configuration`
    * Bucket ID filters apply before configuration reads, so `--filter='Type=s3_bucket;Name=id;Value=my-bucket'` needs access to that bucket only. A denied configuration read stops the import instead of omitting the setting.
    * To read only analytics, Intelligent-Tiering, inventory, metrics or Object Lock settings, filter their types by `bucket` or `id`. Quote named IDs to preserve the colon, for example `--filter="Type=s3_bucket_inventory;Name=id;Value='my-bucket:weekly'"`. Object Lock uses the bucket name. This imports configuration, not report contents or object retention records.
    * The provider cannot parse a second colon in `bucket:configuration`. Terraformer reports and skips those configurations, or stops if selected by exact ID.
*   `s3control`
    * `aws_s3_account_public_access_block` (in `us-east-1` or without an explicit region). S3 returns effective settings. Only mixed flag values prove account-level configuration; all-on and all-off can come from [Organizations policies](https://docs.aws.amazon.com/organizations/latest/userguide/orgs_manage_policies_s3.html). Terraformer warns and skips ambiguous blocks, or stops if a typed filter selects one. With [`--strict`](import-outcome.md), check the account and its policies, then accept the skip with `--strict-accept=operator-input`. Keep existing blocks in configuration or remove them from state **without destroying them**.
    * `aws_s3_access_point` (use `account-id:name` or the Outposts ARN). The access point ARN must belong to the caller's account. For general purpose buckets in another account, Terraformer preserves `bucket_account_id`. Unverifiable ownership is reported and skipped, or rejected for an exact ID. Denied policy reads stop discovery.
    * `aws_s3control_access_grant`
    * `aws_s3control_access_grants_instance`
    * `aws_s3control_access_grants_instance_resource_policy`
    * `aws_s3control_access_grants_location`
    * `aws_s3control_access_point_policy`
    * `aws_s3control_multi_region_access_point`
    * `aws_s3control_object_lambda_access_point`
    * `aws_s3control_object_lambda_access_point_policy`
    * `aws_s3control_storage_lens_configuration`
*   `s3tables`
    * `aws_s3tables_table_bucket`
    * `aws_s3tables_namespace`
    * `aws_s3tables_table`
    * `aws_s3tables_table_bucket_policy`
    * `aws_s3tables_table_policy`
*   `sagemaker`
    * [AWS ended SageMaker Edge Manager](https://docs.aws.amazon.com/sagemaker/latest/dg/edge-eol.html) on April 26, 2024. Device fleets are no longer imported. Remove `aws_sagemaker_device_fleet` filters and regenerate affected plans in a fresh directory.
    * `aws_sagemaker_algorithm`
    * `aws_sagemaker_app`
    * `aws_sagemaker_app_image_config`
    * `aws_sagemaker_code_repository`
    * `aws_sagemaker_data_quality_job_definition`
    * `aws_sagemaker_domain`
    * `aws_sagemaker_endpoint`
    * `aws_sagemaker_endpoint_configuration`
    * `aws_sagemaker_feature_group`
    * `aws_sagemaker_flow_definition`
    * `aws_sagemaker_image`
    * `aws_sagemaker_image_version`
    * `aws_sagemaker_mlflow_app`
    * `aws_sagemaker_mlflow_tracking_server`
    * `aws_sagemaker_model_card`
    * `aws_sagemaker_model`
    * `aws_sagemaker_model_package_group`
    * `aws_sagemaker_model_package_group_policy`
    * `aws_sagemaker_monitoring_schedule`
    * `aws_sagemaker_notebook_instance`
    * `aws_sagemaker_notebook_instance_lifecycle_configuration`
    * `aws_sagemaker_pipeline`
    * `aws_sagemaker_project`
    * `aws_sagemaker_servicecatalog_portfolio_status`
    * `aws_sagemaker_space`
    * `aws_sagemaker_studio_lifecycle_config`
    * `aws_sagemaker_user_profile`
    * `aws_sagemaker_workforce`
    * `aws_sagemaker_workteam`
*   `scheduler`
    * `aws_scheduler_schedule`
    * `aws_scheduler_schedule_group`
    * Groups being deleted are skipped with their schedules. Target input is imported as is: review it before sharing output.
*   `secretsmanager`
    * `aws_secretsmanager_secret`
    * `aws_secretsmanager_secret_policy`
    * `aws_secretsmanager_secret_rotation`
    * Terraformer reads metadata, resource policies and rotation settings, never secret values or versions. It skips secrets pending deletion, managed by another AWS service, or replicated from another region. Import the primary region to manage replicas.
*   `securityhub`
    * `aws_securityhub_action_target`
    * `aws_securityhub_account`
    * `aws_securityhub_automation_rule`
    * `aws_securityhub_configuration_policy`
    * `aws_securityhub_configuration_policy_association`
    * `aws_securityhub_finding_aggregator`
    * `aws_securityhub_insight`
    * `aws_securityhub_member`
    * `aws_securityhub_organization_admin_account`
    * `aws_securityhub_organization_configuration`
    * `aws_securityhub_product_subscription`
    * `aws_securityhub_standards_subscription`
*   `servicecatalog`
    * `aws_servicecatalog_portfolio`
*   `ses`
    * `aws_ses_configuration_set`
    * `aws_ses_domain_identity`
    * `aws_ses_email_identity`
    * `aws_ses_receipt_rule`
    * `aws_ses_receipt_rule_set`
    * `aws_ses_template`
*   `sesv2`
    * `aws_sesv2_account_suppression_attributes`
    * `aws_sesv2_account_vdm_attributes`
    * `aws_sesv2_configuration_set`
    * `aws_sesv2_configuration_set_event_destination`
    * `aws_sesv2_contact_list`
    * `aws_sesv2_dedicated_ip_assignment`
    * `aws_sesv2_dedicated_ip_pool`
    * `aws_sesv2_email_identity`
    * `aws_sesv2_email_identity_feedback_attributes`
    * `aws_sesv2_email_identity_mail_from_attributes`
    * `aws_sesv2_email_identity_policy`
*   `sfn`
    * `aws_sfn_activity`
    * `aws_sfn_state_machine`
*   `sg`
    * `aws_security_group`
    * `aws_security_group_rule` (if a rule cannot be inlined)
    * `aws_vpc_security_group_egress_rule` (only with `SPLIT_SG_RULES=standalone`)
    * `aws_vpc_security_group_ingress_rule` (only with `SPLIT_SG_RULES=standalone`)
    * By default, groups list their rules inline. Set `SPLIT_SG_RULES=standalone` to write one resource per rule ID instead and leave `ingress` and `egress` out of every group. This also needs `ec2:DescribeSecurityGroupRules`. Rules of default groups and of groups that other accounts own are skipped and counted in the import report. Any other value writes `aws_security_group_rule` resources. Never mix the forms on one group: Terraform removes the rules that an inline list does not contain.
    * Discovery skips the VPC default group and groups not owned by the caller's account. References to those groups remain external IDs.
*   `sns`
    * `aws_sns_topic`
    * `aws_sns_topic_data_protection_policy`
    * `aws_sns_topic_policy`
    * `aws_sns_topic_subscription`
    * The policy AWS assigns to a new topic is not imported. Customized policies belong to `aws_sns_topic_policy`, not to the topic.
    * Subscriptions that are unconfirmed, use email, or belong to another account are skipped. HTTP and HTTPS subscriptions are also skipped, and logged by ARN, if the endpoint may carry a credential: userinfo, a query, or a path segment that looks like a key. This account's subscriptions to topics in other accounts are not discovered.
*   `ssoadmin`
    * `aws_ssoadmin_account_assignment`
    * `aws_ssoadmin_customer_managed_policy_attachment`
    * `aws_ssoadmin_instance_access_control_attributes`
    * `aws_ssoadmin_managed_policy_attachment`
    * `aws_ssoadmin_permission_set`
    * `aws_ssoadmin_permission_set_inline_policy`
    * `aws_ssoadmin_permissions_boundary_attachment`
*   `sqs`
    * `aws_sqs_queue`
    * `aws_sqs_queue_policy`
    * `aws_sqs_queue_redrive_allow_policy`
    * `aws_sqs_queue_redrive_policy`
*   `ssm`
    * `aws_ssm_activation`
    * `aws_ssm_association`
    * `aws_ssm_default_patch_baseline`
    * `aws_ssm_document`
    * `aws_ssm_maintenance_window`
    * `aws_ssm_maintenance_window_target`
    * `aws_ssm_maintenance_window_task`
    * `aws_ssm_parameter`
    * `aws_ssm_patch_baseline`
    * `aws_ssm_patch_group`
    * `aws_ssm_resource_data_sync`
    * `aws_ssm_service_setting`
    * `SecureString` parameters are skipped with a message, or rejected if selected by exact ID, because the provider decrypts them. Terraform also stores the decrypted value in state if you import or refresh one yourself. To manage one without that, create it with `value_wo` instead of `value`.
    * `String` and `StringList` values are written to configuration and state as they are, with a warning. Review them for secrets before sharing output. Parameters are skipped if the value has a private key or a URL with a password.
    * Lambda payloads and Step Functions input of maintenance window tasks are written in plain text. Terraformer warns about them.
*   `subnet`
    * `aws_subnet`
    * Subnets shared by another account are skipped.
*   `swf`
    * `aws_swf_domain`
    * Deprecated domains are skipped.
*   `transcribe`
    * `aws_transcribe_language_model`
*   `transit_gateway`
    * `aws_ec2_transit_gateway`
    * `aws_ec2_transit_gateway_connect`
    * `aws_ec2_transit_gateway_connect_peer`
    * `aws_ec2_transit_gateway_metering_policy`
    * `aws_ec2_transit_gateway_metering_policy_entry`
    * `aws_ec2_transit_gateway_multicast_domain`
    * `aws_ec2_transit_gateway_peering_attachment`
    * `aws_ec2_transit_gateway_peering_attachment_accepter`
    * `aws_ec2_transit_gateway_policy_table`
    * `aws_ec2_transit_gateway_policy_table_association`
    * `aws_ec2_transit_gateway_prefix_list_reference`
    * `aws_ec2_transit_gateway_route`
    * `aws_ec2_transit_gateway_route_table`
    * `aws_ec2_transit_gateway_route_table_association`
    * `aws_ec2_transit_gateway_route_table_propagation`
    * `aws_ec2_transit_gateway_vpc_attachment`
    * Routing discovery requires `ec2:DescribeTransitGateways` to establish ownership. Static routes (including blackholes) use `table-id_destination-cidr`; propagated routes are not separate resources. Associations and enabled propagations use `table-id_attachment-id` and exclude the respective default table. For example, `--filter=aws_ec2_transit_gateway_route=tgw-rtb-0123456789abcdef0_10.20.0.0/16` limits route searches to that table.
    * Only account-owned gateways that are available or being modified are imported. Terraformer imports available VPC attachments from the VPC owner's side, even when the gateway is shared.
    * Available gateway-to-gateway peerings are imported from the requester's side. To manage an already accepted peering from the other side, explicitly select `--filter=ec2_transit_gateway_peering_attachment_accepter=tgw-attach-0123456789abcdef0`. Discovery never accepts a request.
    * Only available policy tables on owned gateways and their associated attachments are imported. The association ID is `policy-table-id_attachment-id`. A prefix list reference uses `route-table-id_prefix-list-id`, including blackholes. Owning a reference to a shared prefix list does not imply owning its entries. Import customer-owned lists with `vpc_network`.
    * A gateway's default association route table is skipped with a message; its static routes and prefix list references are still imported with the literal table ID. A table that is only the default for propagation is imported. AWS does not report who created it, so if AWS created it with the gateway, remove it from the generated configuration and state.
*   `verifiedaccess`
    * `aws_verifiedaccess_endpoint`
    * `aws_verifiedaccess_group`
    * `aws_verifiedaccess_instance`
    * `aws_verifiedaccess_trust_provider`
*   `vpc`
    * `aws_vpc`
*   `vpc_endpoint`
    * `aws_vpc_endpoint`
    * Only available endpoints not managed by another AWS service are imported. Endpoints in other states, such as `pendingAcceptance`, are skipped with a message.
*   `vpc_endpoint_service`
    * `aws_vpc_endpoint_service` (available Network or Gateway Load Balancer services only)
    * `aws_vpc_endpoint_connection_notification`
    * Only notifications on endpoint services this account provides, or on endpoints it owns, are imported. Others are reported and skipped, or rejected by exact ID. The SNS topic is referenced by ARN and is not imported.
    * Requires `ec2:DescribeVpcEndpointServiceConfigurations`, `ec2:DescribeVpcEndpointServicePermissions` and `ec2:DescribeVpcEndpointConnectionNotifications`, plus `ec2:DescribeVpcEndpoints` for notifications on endpoints. Allowed principals are managed inline. Use `--filter=vpc_endpoint_service=vpce-svc-0123456789abcdef0` or `--filter=vpc_endpoint_connection_notification=vpce-nfn-0123456789abcdef0` to narrow discovery to that type.
*   `vpclattice`
    * `aws_vpclattice_access_log_subscription`
    * `aws_vpclattice_auth_policy`
    * `aws_vpclattice_listener`
    * `aws_vpclattice_listener_rule`
    * `aws_vpclattice_resource_policy`
    * `aws_vpclattice_service`
    * `aws_vpclattice_service_network`
    * `aws_vpclattice_service_network_service_association`
    * `aws_vpclattice_service_network_vpc_association`
    * `aws_vpclattice_target_group`
*   `vpc_network`
    * `aws_flow_log` (active VPC logs, not log records). Logs on subnets, interfaces or transit gateways are reported and skipped, or rejected by exact ID.
    * `aws_ec2_managed_prefix_list` (customer-owned lists with inline entries, excluding IPAM resolver targets)
    * `aws_vpc_dhcp_options`
    * `aws_vpc_dhcp_options_association`
    * `aws_egress_only_internet_gateway`
    * Only available, account-owned VPCs qualify for attachments and logs. EC2 does not label the default DHCP set, so sets with default values and their bindings are skipped. They count as `operator-input`, because you can delete the default set and create the same again. If you do not need them, pass [`--strict-accept=operator-input`](import-outcome.md). Association state IDs are `dopt-…-vpc-…`; use the VPC ID for `terraform import`. Use a typed filter such as `--filter=ec2_managed_prefix_list=pl-0123456789abcdef0` to limit discovery.
*   `vpc_peering`
    * `aws_vpc_peering_connection`
    * Only active connections in the requester's account and region are imported. Pending connections are reported and skipped, or rejected by exact ID. Cross-region or cross-account accepter DNS options remain under the peer's control. Use `--filter=vpc_peering_connection=pcx-0123456789abcdef0` to narrow discovery.
*   `vpn_connection`
    * `aws_vpn_connection`
    * Tunnel pre-shared keys and the customer gateway configuration, which contains them, are left out of generated configuration and state. Neither is needed to plan or apply without changing a key. A later Terraform refresh still reads them into state, so protect it. AWS redacts keys that it stores in Secrets Manager.
*   `vpn_gateway`
    * `aws_vpn_gateway`
*   `wafv2_cloudfront`
    * `aws_wafv2_ip_set`
    * `aws_wafv2_regex_pattern_set`
    * `aws_wafv2_rule_group`
    * `aws_wafv2_web_acl`
    * `aws_wafv2_web_acl_logging_configuration`
    * Web ACLs and logging configurations created by Firewall Manager are skipped. For customer web ACLs, the rule that Shield Advanced adds for automatic mitigation is not imported.
    * These resources are always read from `us-east-1` when `--regions` is set.
*   `wafv2_regional`
    * `aws_wafv2_ip_set`
    * `aws_wafv2_regex_pattern_set`
    * `aws_wafv2_rule_group`
    * `aws_wafv2_web_acl`
    * `aws_wafv2_web_acl_association`
    * `aws_wafv2_web_acl_logging_configuration`
    * Web ACLs and logging configurations created by Firewall Manager are skipped. For customer web ACLs, the rule that Shield Advanced adds for automatic mitigation is not imported.
*   `workspaces`
    * `aws_workspaces_directory`
    * `aws_workspaces_ip_group`
    * `aws_workspaces_workspace`
    * Includes registered directories without a WorkSpace, and pool directories.
*   `xray`
    * `aws_xray_sampling_rule`

#### Arguments that would replace a healthy resource

AWS can change some settings by itself, and the provider replaces the resource if the configuration has another value.
Terraformer leaves these arguments out. The plan after an import stays empty, and the setting stays as it is.

| Type | Left out | What changes it | What a rebuilt resource gets |
|---|---|---|---|
| `aws_db_instance` | `availability_zone` | A Multi-AZ failover | A zone that AWS selects |
| `aws_dms_replication_instance` | `availability_zone` | A Multi-AZ failover | A zone that AWS selects |
| `aws_redshift_cluster` | `availability_zone` | A failover or relocation. Terraform would move the cluster back or refuse the plan. | A zone that AWS selects |
| `aws_glue_catalog_table` | `partition_index`, which `aws_glue_partition_index` owns | An index that is added or removed | No indexes |
| `aws_emr_cluster` | `step` | Every new step | No steps, and it keeps running. Set `keep_job_flow_alive_when_no_steps = false` if it should end by itself. |
| `aws_instance` | `associate_public_ip_address` | A stop, a start or an Elastic IP | The default of its subnet |
| `aws_instance` | `host_id` | A start on another dedicated host, or a host that AWS recovers or maintains | A host that AWS selects. The import log names the instances with host affinity. |
| `aws_instance` | `ebs_block_device` | A data volume that is detached, or attached next to another one | Only the volumes of its image |

Import data volumes and their attachments with `--resources=ebs`. The import log names the instances that have them.
A replacement deletes the data volumes that are set to be deleted with their instance.

One setting stays in the configuration. If an `aws_emr_cluster` uses instance fleets and managed scaling, AWS can resize the core fleet, and the next plan replaces the cluster.
Add `lifecycle { ignore_changes = [core_instance_fleet] }` to such a cluster. The import log names every cluster with a core fleet.

Terraformer 0.21.0 and earlier wrote these arguments. Before you plan with such a configuration again, remove them or import again.
Do not apply a plan that replaces one of these resources because of them.
An `aws_instance` whose launch template version was deleted needs `lifecycle { ignore_changes = [launch_template] }` instead.

#### Recover organization state

Terraformer 0.20.0 and earlier wrote an `aws_organizations_organization`
resource for every account in the organization. All of them refer to one
organization, so destroying any of them can delete it. Do not run `apply` or
`destroy` until the last step shows no changes.

1. Back up the state: `terraform state pull > backup.tfstate`.
2. List the resources, including those in modules:
   `terraform state list | grep 'aws_organizations_organization\.'`.
   Ignore data sources, which have `data.` before the type.
3. Run `terraform state rm 'ADDRESS'` for each one. This changes the state, not AWS.
4. Keep exactly one of the generated blocks. Remove the others and their outputs.
   In the block you keep:
    * Keep `feature_set`, `aws_service_access_principals` and
      `enabled_policy_types` as generated.
    * Do not set `return_organization_only`. With it, the provider stops reading
      those lists, so a plan no longer shows that they differ from AWS.
    * Add `lifecycle { prevent_destroy = true }`.

   Where a reference to a removed block meant an account, point it to the
   matching `aws_organizations_account`.
5. Import the organization into that block, with credentials of the management
   account. The provider rejects any other organization's ID:
   `terraform import 'ADDRESS' "$(aws organizations describe-organization --query Organization.Id --output text)"`.
6. Run `terraform plan`. Continue only if it shows **no changes at all** to
   `aws_organizations_organization`, including updates in place.

An update in place is dangerous here, and `prevent_destroy` does not stop it.
Terraform disables every service principal and policy type that is in AWS but
missing from the block. Services then lose their access to the organization, and
AWS [detaches all policies of a disabled type](https://docs.aws.amazon.com/organizations/latest/userguide/disable-policy-type.html).
If service control policies are enabled again, only `FullAWSAccess` is attached.
A missing `feature_set` means `ALL`, which starts enabling all features in an
organization that has only consolidated billing.

If the plan shows an update, the settings changed after the block was generated.
Run `terraform state show 'ADDRESS'`, copy those three arguments into the block,
and plan again. Do not apply the update to make it go away.

#### Global services

AWS services that are global will be imported without specified region even if several regions will be passed. It is to ensure only one representation of an AWS resource is imported.

List of global AWS services:
*   `budgets`
*   `cloudfront`
*   `ecrpublic`
*   `globalaccelerator`
*   `iam`
*   `organization`
*   `route53`

#### Attribute filters

Attribute filters allow filtering across different resource types by its attributes.

```
terraformer import aws --resources=ec2_instance,ebs --filter="Name=tags.costCenter;Value=20000:'20001:1'" --regions=eu-west-1
```
Will only import AWS EC2 instances along with EBS volumes annotated with tag `costCenter` with values `20000` or `20001:1`. Attribute filters are by default applicable to all resource types although it's possible to specify to what resource type a given filter should be applicable to by providing `Type=<type>` parameter. For example:
```
terraformer import aws --resources=ec2_instance,ebs --filter="Type=instance;Name=tags.costCenter;Value=20000:'20001:1'" --regions=eu-west-1
```
`ec2_instance` selects the service. `Type=instance` applies the filter only to `aws_instance` resources, leaving EBS volumes unfiltered.

Few more examples - How to import ec2 instance based on instance name and id
```
terraformer import aws --resources=ec2_instance --filter="Name=tags.Name;Value=Terraformer" --regions=us-east-1
```
This command imports ec2 instance having name as Terraformer.
```
terraformer import aws --resources=ec2_instance --filter="Name=id;Value=i-0xxxxxxxxx" --regions=us-east-1
```
This command imports ec2 instance having instance-id as i-0xxxxxxxxx.

Due to fact API Gateway generates a lot of resources, it's possible to issue a filtering query to retrieve resources related to a given REST API by tags. To fetch resources related to a REST API resource with a tag `STAGE` and value `dev`, add parameter `--filter="Type=api_gateway_rest_api;Name=tags.STAGE;Value=dev"`.

If a service imports several types, a filter for one of them usually leaves out the types that no filter names. If you select a Data Pipeline definition or an SQS queue policy by its ID, a filter for the pipeline or the queue does not hide it. In AppConfig, AppSync and SQS, a filter for another field of a dependent type selects only below the applications, APIs or queues that their own ID filter selects.

#### SQS queues retrieval

Terraformer follows all [ListQueues](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_ListQueues.html) pages in each selected region, up to 1,000 queues per page. To limit discovery to queue names starting with a specific prefix, set the optional `SQS_PREFIX` environment variable.
