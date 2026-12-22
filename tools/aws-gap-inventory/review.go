// SPDX-License-Identifier: Apache-2.0

package main

import "strings"

// This file holds the judgments the provider source cannot settle. Scanned
// facts win over it, and an entry whose resource gains support or an exclusion
// no longer has any effect.

type reviewedClass struct {
	class  string
	reason string
	// owner is the type that manages the same object. The judgment applies only
	// while Terraformer implements it.
	owner string
}

const lifecycleReference = "https://docs.aws.amazon.com/general/latest/gr/service-lifecycle.html"

// closedServices lists provider service packages, or single types, that AWS no
// longer opens to new customers. Existing customers can still have resources.
var closedServices = map[string]string{
	"apprunner":                        "maintenance since 2026-03-31",
	"auditmanager":                     "maintenance since 2026-03-31",
	"cloudsearch":                      "maintenance since 2024-07-25",
	"codecatalyst":                     "maintenance since 2025-11-07",
	"codegurureviewer":                 "maintenance since 2025-10-07",
	"dataexchange":                     "sunset, support ends 2028-02-28",
	"devopsguru":                       "sunset, support ends 2027-09-29",
	"glacier":                          "maintenance since 2025-10-07",
	"m2":                               "maintenance since 2026-06-30",
	"qbusiness":                        "maintenance since 2026-06-30",
	"route53recoveryreadiness":         "maintenance since 2026-03-31",
	"servicecatalogappregistry":        "maintenance since 2026-06-30",
	"ssmcontacts":                      "maintenance since 2025-11-07",
	"ssmincidents":                     "maintenance since 2025-11-07",
	"timestreamquery":                  "maintenance since 2025-06-20",
	"timestreamwrite":                  "maintenance since 2025-06-20",
	"workmail":                         "sunset, support ends 2027-03-31",
	"workspacesweb":                    "maintenance since 2026-09-29",
	"aws_rds_custom_db_engine_version": "sunset for Oracle, support ends 2027-03-31",
	"aws_storagegateway_file_system_association": "maintenance since 2024-10-28",
	"aws_workspaces_pool":                        "sunset, support ends 2027-12-31",
}

func lifecycleStage(resource, declaredAt string) string {
	stage := closedServices[resource]
	if parts := strings.Split(declaredAt, "/"); stage == "" && len(parts) > 2 {
		stage = closedServices[parts[2]]
	}
	if stage == "" {
		return ""
	}
	return "AWS service in " + stage + ", see " + lifecycleReference
}

// recoveredFields are required arguments that import tests ignore although Read
// recovers them.
var recoveredFields = map[string]bool{
	// Read decodes and normalizes the submitted form.
	"aws_bedrock_use_case_for_model_access.form_data": true,
	// Read flattens the compacted JSON document.
	"aws_sagemaker_model_card.content": true,
	// Read falls back to the PTR record.
	"aws_eip_domain_name.domain_name": true,
	// Read loads the current revision and its capacity providers.
	"aws_ecs_daemon.capacity_provider_arns":     true,
	"aws_ecs_daemon.daemon_task_definition_arn": true,
}

var reviewedGroups = []struct {
	class     string
	reason    string
	resources string
}{
	{classImportFormat, "importer splits on / but the documentation uses :", "codepipeline_custom_action_type"},

	{classSecret, "requires a password for InfluxDB V2, which AWS does not return", "timestreaminfluxdb_db_cluster"},

	{classAction, "registers or purchases a domain; aws_route53domains_registered_domain adopts an existing one", "route53domains_domain"},
	{classAction, "is a one-time capacity request", "spot_instance_request"},
	{classAction, "is a build output or published revision rather than its configuration", "imagebuilder_image lambdaweb_function_revision lightsail_container_service_deployment_version"},
	{classAction, "is a running or registered instance", "lambdamicrovms_microvm service_discovery_instance"},

	{classSingleton, "adopts an object AWS creates by default", "default_route_table default_security_group default_subnet default_vpc default_vpc_dhcp_options securityhub_standards_control securityhub_standards_control_association servicequotas_service_quota xray_indexing_rule directory_service_directory_setting"},
	{classSingleton, "is one setting per account or Region", "account_alternate_contact account_primary_contact account_region bedrock_enforced_guardrail_configuration ce_cost_allocation_tag ec2_allowed_images_settings ec2_availability_zone_group ec2_default_credit_specification emr_block_public_access_configuration networkflowmonitor_scope observabilityadmin_dataset_integration quicksight_account_custom_permission ebs_snapshot_block_public_access ec2_serial_console_access securityhub_account_v2 securityhub_feature_v2 ses_active_receipt_rule_set spot_datafeed_subscription vpc_block_public_access_options"},
	{classSingleton, "is organization-wide or delegates administration", "cloudtrail_organization_delegated_admin_account cloudwatchomni_organization_access_grant cloudwatchomni_organization_domain controltower_landing_zone detective_organization_configuration fms_admin_account iam_organizations_features inspector2_delegated_admin_account inspector2_enabler macie2_organization_admin_account networksecuritymanager_admin_account observabilityadmin_centralization_rule_for_organization observabilityadmin_telemetry_rule_for_organization organizations_aws_service_access organizations_delegated_administrator organizations_resource_policy servicequotas_template ssoadmin_region vpc_ipam_organization_admin_account"},

	{classHighValue, "is a widely used VPC, load balancing or DNS building block", "ec2_client_vpn_authorization_rule ec2_client_vpn_endpoint ec2_client_vpn_network_association ec2_client_vpn_route ec2_managed_prefix_list egress_only_internet_gateway flow_log networkfirewall_firewall networkfirewall_firewall_policy networkfirewall_logging_configuration networkfirewall_rule_group route53profiles_association route53profiles_profile service_discovery_http_namespace service_discovery_private_dns_namespace service_discovery_public_dns_namespace service_discovery_service vpc_dhcp_options vpc_dhcp_options_association vpc_ipv4_cidr_block_association"},
	{classHighValue, "is a widely used compute, scaling or image resource", "ami autoscaling_lifecycle_hook autoscaling_policy autoscaling_schedule dlm_lifecycle_policy imagebuilder_component imagebuilder_distribution_configuration imagebuilder_image_pipeline imagebuilder_image_recipe imagebuilder_infrastructure_configuration synthetics_canary"},
	{classHighValue, "is a widely used deployment or API resource", "amplify_app amplify_branch api_gateway_domain_name api_gateway_method_settings codeartifact_domain codeartifact_repository codeconnections_connection codedeploy_deployment_config codedeploy_deployment_group codestarnotifications_notification_rule"},
	{classHighValue, "is a widely used data, storage or streaming resource", "dax_cluster dax_parameter_group dax_subnet_group fsx_lustre_file_system fsx_ontap_file_system fsx_ontap_storage_virtual_machine fsx_ontap_volume fsx_openzfs_file_system fsx_openzfs_volume fsx_windows_file_system keyspaces_keyspace keyspaces_table kinesisanalyticsv2_application mskconnect_connector mskconnect_custom_plugin mskconnect_worker_configuration transfer_server transfer_ssh_key transfer_user"},
	{classHighValue, "is a widely used monitoring, cost or governance resource", "ce_anomaly_monitor ce_anomaly_subscription ce_cost_category cloudwatch_metric_stream cur_report_definition grafana_workspace kms_replica_key oam_link oam_sink prometheus_alert_manager_definition prometheus_rule_group_namespace prometheus_workspace ram_principal_association ram_resource_association ram_resource_share rolesanywhere_profile rolesanywhere_trust_anchor rum_app_monitor"},
}

// duplicateOwners maps an implemented type to the types that manage part of the
// same object.
var duplicateOwners = map[string]string{
	"api_gateway_rest_api":                        "api_gateway_rest_api_policy",
	"autoscaling_group":                           "autoscaling_group_tag autoscaling_traffic_source_attachment",
	"cloudformation_stack_set_instance":           "cloudformation_stack_instances",
	"cloudwatch_event_bus_policy":                 "cloudwatch_event_permission",
	"cognito_user_pool_client":                    "cognito_managed_user_pool_client",
	"dynamodb_table":                              "dynamodb_global_secondary_index dynamodb_table_replica dynamodb_tag",
	"ecs_cluster":                                 "ecs_tag",
	"eip":                                         "eip_association",
	"elasticache_user_group":                      "elasticache_user_group_association",
	"iam_group_policy":                            "iam_group_policies_exclusive",
	"iam_group_policy_attachment":                 "iam_group_policy_attachments_exclusive",
	"iam_role_policy":                             "iam_role_policies_exclusive",
	"iam_role_policy_attachment":                  "iam_role_policy_attachments_exclusive",
	"iam_user_policy":                             "iam_user_policies_exclusive",
	"iam_user_policy_attachment":                  "iam_user_policy_attachments_exclusive",
	"internet_gateway":                            "internet_gateway_attachment",
	"kms_key":                                     "kms_key_policy",
	"lambda_permission":                           "lambda_resource_policy",
	"nat_gateway":                                 "nat_gateway_eip_association",
	"network_acl":                                 "network_acl_association network_acl_rule",
	"network_interface":                           "network_interface_attachment network_interface_sg_attachment",
	"opensearch_vpc_endpoint":                     "elasticsearch_vpc_endpoint",
	"organizations_account":                       "organizations_tag",
	"redshift_cluster":                            "redshift_cluster_iam_roles",
	"route_table":                                 "route",
	"secretsmanager_secret":                       "secretsmanager_tag",
	"security_group":                              "vpc_security_group_egress_rule vpc_security_group_ingress_rule vpc_security_group_rules_exclusive",
	"ssoadmin_customer_managed_policy_attachment": "ssoadmin_customer_managed_policy_attachments_exclusive",
	"ssoadmin_managed_policy_attachment":          "ssoadmin_managed_policy_attachments_exclusive",
	"vpc_endpoint":                                "vpc_endpoint_policy vpc_endpoint_private_dns vpc_endpoint_route_table_association vpc_endpoint_security_group_association vpc_endpoint_subnet_association",
	"vpc_peering_connection":                      "vpc_peering_connection_options",
	"wafv2_web_acl":                               "wafv2_web_acl_rule wafv2_web_acl_rule_group_association",
}

func reviewedClasses() map[string]reviewedClass {
	classes := map[string]reviewedClass{}
	for _, group := range reviewedGroups {
		for _, name := range strings.Fields(group.resources) {
			classes["aws_"+name] = reviewedClass{class: group.class, reason: group.reason}
		}
	}
	for owner, names := range duplicateOwners {
		for _, name := range strings.Fields(names) {
			classes["aws_"+name] = reviewedClass{class: classDuplicateOwner, reason: "manages part of", owner: "aws_" + owner}
		}
	}
	return classes
}
