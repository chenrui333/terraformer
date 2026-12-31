// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV2"

	"github.com/chenrui333/terraformer/internal/retired"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/zclconf/go-cty/cty"
)

type DatadogProvider struct { //nolint
	terraformutils.Provider
	apiKey        string
	appKey        string
	apiURL        string
	validate      bool
	auth          context.Context
	datadogClient *datadog.APIClient
	requested     []string
}

// Init check env params and initialize API Client
func (p *DatadogProvider) Init(args []string) error {
	p.apiKey = ""
	p.appKey = ""
	p.apiURL = ""
	p.validate = false
	p.auth = nil
	p.datadogClient = nil

	apiKeyArg := optionalInitArg(args, 0)
	appKeyArg := optionalInitArg(args, 1)
	apiURLArg := optionalInitArg(args, 2)
	validateArg := optionalInitArg(args, 3)
	var apiKey, appKey, apiURL string
	validate := true

	switch {
	case validateArg != "":
		parsedValidate, validateErr := strconv.ParseBool(validateArg)
		if validateErr != nil {
			return fmt.Errorf(`invalid validate arg : %w`, validateErr)
		}
		validate = parsedValidate
	case os.Getenv("DATADOG_VALIDATE") != "":
		parsedValidate, validateErr := strconv.ParseBool(os.Getenv("DATADOG_VALIDATE"))
		if validateErr != nil {
			return fmt.Errorf(`invalid DATADOG_VALIDATE env var : %w`, validateErr)
		}
		validate = parsedValidate
	}

	if apiKeyArg != "" {
		apiKey = apiKeyArg
	} else {
		if envAPIKey := os.Getenv("DATADOG_API_KEY"); envAPIKey != "" {
			apiKey = envAPIKey
		} else if validate {
			return errors.New("api-key requirement")
		}
	}

	if appKeyArg != "" {
		appKey = appKeyArg
	} else {
		if envAppKey := os.Getenv("DATADOG_APP_KEY"); envAppKey != "" {
			appKey = envAppKey
		} else if validate {
			return errors.New("app-key requirement")
		}
	}

	if apiURLArg != "" {
		apiURL = apiURLArg
	} else if v := os.Getenv("DATADOG_HOST"); v != "" {
		apiURL = v
	}

	// Initialize the Datadog V1 API client
	auth := context.WithValue(
		context.Background(),
		datadog.ContextAPIKeys,
		map[string]datadog.APIKey{
			"apiKeyAuth": {
				Key: apiKey,
			},
			"appKeyAuth": {
				Key: appKey,
			},
		},
	)
	if apiURL != "" {
		parsedAPIURL, parseErr := url.Parse(apiURL)
		// Discovery uses the scheme and host only. Do not send refresh to a
		// different endpoint or repeat a rejected URL in logs or reports.
		if parseErr != nil || parsedAPIURL.Hostname() == "" || !utf8.ValidString(parsedAPIURL.Host) ||
			(parsedAPIURL.Scheme != "https" && parsedAPIURL.Scheme != "http") ||
			parsedAPIURL.User != nil || parsedAPIURL.ForceQuery || parsedAPIURL.RawQuery != "" || parsedAPIURL.Fragment != "" ||
			(parsedAPIURL.Path != "" && parsedAPIURL.Path != "/") {
			return errors.New("datadog API URL must be an HTTP(S) origin without credentials, path, query or fragment")
		}
		// If api url is passed, set and use the api name and protocol on ServerIndex{1}
		auth = context.WithValue(auth, datadog.ContextServerIndex, 1)
		auth = context.WithValue(auth, datadog.ContextServerVariables, map[string]string{
			"name":     parsedAPIURL.Host,
			"protocol": parsedAPIURL.Scheme,
		})
	}
	configV1 := datadog.NewConfiguration()
	// Wait when Datadog limits the request rate. The client gives up after
	// three retries or one minute.
	configV1.RetryConfiguration.EnableRetry = true
	configV1.HTTPClient = &http.Client{Transport: retryAfterTransport{}, Timeout: requestTimeout}
	// Pin refresh to the discovery origin, including the SDK default. An
	// empty api_url lets the Terraform provider select an unrelated DD_HOST.
	site, err := configV1.ServerURLWithContext(auth, "v2.UsersApi.GetCurrentUser")
	if err != nil {
		return errors.New("datadog: cannot resolve discovery site")
	}
	datadogClient := datadog.NewAPIClient(configV1)

	p.apiKey = apiKey
	p.appKey = appKey
	p.apiURL = site
	p.validate = validate
	p.auth = auth
	p.datadogClient = datadogClient

	return nil
}

// VerifiedImportScope binds publication to the discovery site's authenticated
// organization. ListOrgs may also include children, and user IDs change on rotation.
func (p *DatadogProvider) VerifiedImportScope(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	unverified := errors.New("datadog: cannot verify the current organization")
	if p.datadogClient == nil || p.apiKey == "" || p.appKey == "" {
		return "", unverified
	}

	// Keep discovery's SDK keys and server overrides, not caller context values.
	auth, cancel := context.WithTimeout(p.auth, 30*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	current, resp, err := datadogV2.NewUsersApi(p.datadogClient).GetCurrentUser(auth)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
		return "", importreport.WithReason(importreport.ReasonRateLimit, unverified)
	}
	if err != nil || resp == nil || resp.StatusCode != 200 {
		return "", unverified
	}
	user := current.GetData()
	relationships := user.GetRelationships()
	org := relationships.GetOrg()
	data := org.GetData()
	if user.GetType() != datadogV2.USERSTYPE_USERS || data.GetType() != datadogV2.ORGANIZATIONSTYPE_ORGS {
		return "", unverified
	}
	return terraformutils.ImportScopeDigest(ctx, p.GetName(), p.apiURL, data.GetId())
}

func optionalInitArg(args []string, index int) string {
	if len(args) > index {
		return args[index]
	}
	return ""
}

// Throttled reports that Datadog still limits the requests after all retries.
func (*DatadogProvider) Throttled(err error) bool {
	limited := func(e datadog.GenericOpenAPIError) bool { return strings.HasPrefix(e.ErrorMessage, "429 ") }
	if e, ok := errors.AsType[datadog.GenericOpenAPIError](err); ok {
		return limited(e)
	}
	e, ok := errors.AsType[*datadog.GenericOpenAPIError](err)
	return ok && limited(*e)
}

// GetName return string of provider name for Datadog
func (p *DatadogProvider) GetName() string {
	return "datadog"
}

// GetConfig return map of provider config for Datadog
func (p *DatadogProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"api_key":  cty.StringVal(p.apiKey),
		"app_key":  cty.StringVal(p.appKey),
		"api_url":  cty.StringVal(p.apiURL),
		"validate": cty.BoolVal(p.validate),
	})
}

// SetRequestedResources records the selection before a wildcard is expanded.
// Services use it to tell what the user asked for by name.
func (p *DatadogProvider) SetRequestedResources(resources []string) {
	p.requested = slices.Clone(resources)
}

// InitService ...
func (p *DatadogProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		if err := retired.Datadog(serviceName); err != nil {
			return err
		}
		return errors.New(p.GetName() + ": " + serviceName + " not supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		"api-key":       p.apiKey,
		"app-key":       p.appKey,
		"api-url":       p.apiURL,
		"validate":      p.validate,
		"auth":          p.auth,
		"datadogClient": p.datadogClient,
		"broad":         slices.Contains(p.requested, "*") && !slices.Contains(p.requested, serviceName),
	})
	return nil
}

// GetSupportedService return map of support service for Datadog
func (p *DatadogProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"agentless_scanning_aws_scan_options":      &AgentlessScanningAwsScanOptionsGenerator{},
		"agentless_scanning_azure_scan_options":    &AgentlessScanningAzureScanOptionsGenerator{},
		"agentless_scanning_gcp_scan_options":      &AgentlessScanningGcpScanOptionsGenerator{},
		"api_key":                                  &APIKeyGenerator{},
		"app_builder_app":                          &AppBuilderAppGenerator{},
		"apm_retention_filter":                     &APMRetentionFilterGenerator{},
		"apm_retention_filter_order":               &APMRetentionFilterOrderGenerator{},
		"appsec_waf_custom_rule":                   &AppSecWafCustomRuleGenerator{},
		"appsec_waf_exclusion_filter":              &AppSecWafExclusionFilterGenerator{},
		"authn_mapping":                            &AuthnMappingGenerator{},
		"aws_cur_config":                           &AwsCURConfigGenerator{},
		"azure_uc_config":                          &AzureUCConfigGenerator{},
		"cloud_configuration_rule":                 &CloudConfigurationRuleGenerator{},
		"cloud_inventory_sync_config":              &CloudInventorySyncConfigGenerator{},
		"cost_budget":                              &CostBudgetGenerator{},
		"csm_threats_agent_rule":                   &CSMThreatsAgentRuleGenerator{},
		"csm_threats_policy":                       &CSMThreatsPolicyGenerator{},
		"custom_allocation_rule":                   &CustomAllocationRuleGenerator{},
		"dataset":                                  &DatasetGenerator{},
		"datastore":                                &DatastoreGenerator{},
		"dashboard_list":                           &DashboardListGenerator{},
		"dashboard":                                &DashboardGenerator{},
		"dashboard_json":                           &DashboardJSONGenerator{},
		"dashboard_v2":                             &DashboardV2Generator{},
		"deployment_gate":                          &DeploymentGateGenerator{},
		"domain_allowlist":                         &DomainAllowlistGenerator{},
		"downtime":                                 &DowntimeGenerator{},
		"downtime_schedule":                        &DowntimeScheduleGenerator{},
		"gcp_uc_config":                            &GCPUCConfigGenerator{},
		"incident_notification_rule":               &IncidentNotificationRuleGenerator{},
		"incident_notification_template":           &IncidentNotificationTemplateGenerator{},
		"incident_type":                            &IncidentTypeGenerator{},
		"ip_allowlist":                             &IPAllowlistGenerator{},
		"logs_archive":                             &LogsArchiveGenerator{},
		"logs_archive_order":                       &LogsArchiveOrderGenerator{},
		"logs_custom_pipeline":                     &LogsCustomPipelineGenerator{},
		"logs_index":                               &LogsIndexGenerator{},
		"logs_index_order":                         &LogsIndexOrderGenerator{},
		"logs_integration_pipeline":                &LogsIntegrationPipelineGenerator{},
		"logs_metric":                              &LogsMetricGenerator{},
		"logs_pipeline_order":                      &LogsPipelineOrderGenerator{},
		"logs_restriction_query":                   &LogsRestrictionQueryGenerator{},
		"integration_aws_account":                  &IntegrationAWSAccountGenerator{},
		"integration_azure":                        &IntegrationAzureGenerator{},
		"integration_confluent_resource":           &IntegrationConfluentResourceGenerator{},
		"integration_fastly_service":               &IntegrationFastlyServiceGenerator{},
		"integration_gcp":                          &IntegrationGCPGenerator{},
		"integration_ms_teams_tenant_based_handle": &IntegrationMSTeamsTenantBasedHandleGenerator{},
		"integration_pagerduty":                    &IntegrationPagerdutyGenerator{},
		"integration_pagerduty_service_object":     &IntegrationPagerdutyServiceObjectGenerator{},
		"integration_slack_channel":                &IntegrationSlackChannelGenerator{},
		"metric_metadata":                          &MetricMetadataGenerator{},
		"metric_tag_configuration":                 &MetricTagConfigurationGenerator{},
		"monitor":                                  &MonitorGenerator{},
		"monitor_config_policy":                    &MonitorConfigPolicyGenerator{},
		"monitor_json":                             &MonitorJSONGenerator{},
		"monitor_notification_rule":                &MonitorNotificationRuleGenerator{},
		"observability_pipeline":                   &ObservabilityPipelineGenerator{},
		"on_call_escalation_policy":                &OnCallEscalationPolicyGenerator{},
		"on_call_schedule":                         &OnCallScheduleGenerator{},
		"on_call_team_routing_rules":               &OnCallTeamRoutingRulesGenerator{},
		"on_call_user_notification_channel":        &OnCallUserNotificationChannelGenerator{},
		"on_call_user_notification_rule":           &OnCallUserNotificationRuleGenerator{},
		"openapi_api":                              &OpenapiAPIGenerator{},
		"org_connection":                           &OrgConnectionGenerator{},
		"org_group":                                &OrgGroupGenerator{},
		"org_group_membership":                     &OrgGroupMembershipGenerator{},
		"org_group_policy":                         &OrgGroupPolicyGenerator{},
		"organization_settings":                    &OrganizationSettingsGenerator{},
		"powerpack":                                &PowerpackGenerator{},
		"powerpack_v2":                             &PowerpackV2Generator{},
		"reference_table":                          &ReferenceTableGenerator{},
		"rum_application":                          &RumApplicationGenerator{},
		"rum_metric":                               &RumMetricGenerator{},
		"rum_retention_filter":                     &RumRetentionFilterGenerator{},
		"rum_retention_filters_order":              &RumRetentionFiltersOrderGenerator{},
		"security_monitoring_default_rule":         &SecurityMonitoringDefaultRuleGenerator{},
		"security_monitoring_critical_asset":       &SecurityMonitoringCriticalAssetGenerator{},
		"security_monitoring_filter":               &SecurityMonitoringFilterGenerator{},
		"security_monitoring_rule":                 &SecurityMonitoringRuleGenerator{},
		"security_monitoring_suppression":          &SecurityMonitoringSuppressionGenerator{},
		"security_notification_rule":               &SecurityNotificationRuleGenerator{},
		"sensitive_data_scanner_group":             &SensitiveDataScannerGroupGenerator{},
		"sensitive_data_scanner_group_order":       &SensitiveDataScannerGroupOrderGenerator{},
		"sensitive_data_scanner_rule":              &SensitiveDataScannerRuleGenerator{},
		"service_account":                          &ServiceAccountGenerator{},
		"service_account_application_key":          &ServiceAccountApplicationKeyGenerator{},
		"service_definition_yaml":                  &ServiceDefinitionYAMLGenerator{},
		"service_level_objective":                  &ServiceLevelObjectiveGenerator{},
		"slo_correction":                           &SLOCorrectionGenerator{},
		"software_catalog":                         &SoftwareCatalogGenerator{},
		"spans_metric":                             &SpansMetricGenerator{},
		"synthetics_concurrency_cap":               &SyntheticsConcurrencyCapGenerator{},
		"synthetics_global_variable":               &SyntheticsGlobalVariableGenerator{},
		"synthetics_private_location":              &SyntheticsPrivateLocationGenerator{},
		"synthetics_suite":                         &SyntheticsSuiteGenerator{},
		"synthetics_test":                          &SyntheticsTestGenerator{},
		"tag_pipeline_ruleset":                     &TagPipelineRulesetGenerator{},
		"team":                                     &TeamGenerator{},
		"team_connection":                          &TeamConnectionGenerator{},
		"team_hierarchy_links":                     &TeamHierarchyLinksGenerator{},
		"team_link":                                &TeamLinkGenerator{},
		"team_membership":                          &TeamMembershipGenerator{},
		"team_notification_rule":                   &TeamNotificationRuleGenerator{},
		"team_permission_setting":                  &TeamPermissionSettingGenerator{},
		"team_sync":                                &TeamSyncGenerator{},
		"user":                                     &UserGenerator{},
		"webhook":                                  &WebhookGenerator{},
		"workflow_automation":                      &WorkflowAutomationGenerator{},
		"role":                                     &RoleGenerator{},
	}
}

// GetResourceConnections return map of resource connections for Datadog
func (p DatadogProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"apm_retention_filter_order": {
			"apm_retention_filter": {
				"filter_ids", "id",
			},
		},
		"dashboard": {
			"monitor": {
				"widget.alert_graph_definition.alert_id", "id",
				"widget.group_definition.widget.alert_graph_definition.alert_id", "id",
				"widget.alert_value_definition.alert_id", "id",
				"widget.group_definition.widget.alert_value_definition.alert_id", "id",
			},
			"monitor_json": {
				"widget.alert_graph_definition.alert_id", "id",
				"widget.group_definition.widget.alert_graph_definition.alert_id", "id",
				"widget.alert_value_definition.alert_id", "id",
				"widget.group_definition.widget.alert_value_definition.alert_id", "id",
			},
			"service_level_objective": {
				"widget.service_level_objective_definition.slo_id", "id",
				"widget.group_definition.widget.service_level_objective_definition.slo_id", "id",
			},
		},
		"dashboard_list": {
			"dashboard": {
				"dash_item.dash_id", "id",
			},
		},
		"downtime": {
			"monitor": {
				"monitor_id", "id",
			},
			"monitor_json": {
				"monitor_id", "id",
			},
		},
		"downtime_schedule": {
			"monitor": {
				"monitor_identifier.monitor_id", "id",
			},
			"monitor_json": {
				"monitor_identifier.monitor_id", "id",
			},
		},
		"on_call_escalation_policy": {
			"on_call_schedule": {
				"step.target.schedule", "id",
			},
			"team": {
				"teams", "id",
				"step.target.team", "id",
			},
			"user": {
				"step.target.user", "id",
			},
		},
		"on_call_schedule": {
			"team": {
				"teams", "id",
			},
			"user": {
				"layer.users", "id",
			},
		},
		"on_call_team_routing_rules": {
			"on_call_escalation_policy": {
				"rule.escalation_policy", "id",
			},
			"team": {
				"id", "id",
			},
		},
		"on_call_user_notification_channel": {
			"user": {
				"user_id", "id",
			},
		},
		"on_call_user_notification_rule": {
			"on_call_user_notification_channel": {
				"channel_id", "id",
			},
			"user": {
				"user_id", "id",
			},
		},
		"rum_retention_filter": {
			"rum_application": {
				"application_id", "id",
			},
		},
		"rum_retention_filters_order": {
			"rum_application": {
				"application_id", "id",
			},
		},
		"team_connection": {
			"team": {
				"team.id", "id",
			},
		},
		"team_hierarchy_links": {
			"team": {
				"parent_team_id", "id",
				"sub_team_id", "id",
			},
		},
		"logs_archive": {
			"integration_aws_account": {
				"s3.account_id", "aws_account_id",
				"s3_archive.account_id", "aws_account_id",
			},
			"integration_gcp": {
				"gcs.project_id", "project_id",
				"gcs.client_email", "client_email",
				"gcs_archive.project_id", "project_id",
				"gcs_archive.client_email", "client_email",
			},
			"integration_azure": {
				"azure.client_id", "client_id",
				"azure.tenant_id", "tenant_name",
				"azure_archive.client_id", "client_id",
				"azure_archive.tenant_id", "tenant_name",
			},
		},
		"logs_archive_order": {
			"logs_archive": {
				"archive_ids", "id",
			},
		},
		"logs_index_order": {
			"logs_index": {
				"indexes", "id",
			},
		},
		"logs_pipeline_order": {
			"logs_integration_pipeline": {
				"pipelines", "id",
			},
			"logs_custom_pipeline": {
				"pipelines", "id",
			},
		},
		"monitor": {
			"role": {
				"restricted_roles", "id",
			},
		},
		"service_level_objective": {
			"monitor": {
				"monitor_ids", "id",
			},
			"monitor_json": {
				"monitor_ids", "id",
			},
		},
		"sensitive_data_scanner_group_order": {
			"sensitive_data_scanner_group": {
				"group_ids", "id",
			},
		},
		"sensitive_data_scanner_rule": {
			"sensitive_data_scanner_group": {
				"group_id", "id",
			},
		},
		"synthetics_test": {
			"synthetics_private_location": {
				"locations", "id",
			},
		},
		"synthetics_suite": {
			"synthetics_test": {
				"tests.public_id", "id",
			},
		},
		"synthetics_global_variable": {
			"synthetics_test": {
				"parse_test_id", "id",
			},
		},
		"user": {
			"role": {
				"roles", "id",
			},
		},
	}
}

// GetProviderData return map of provider data for Datadog
func (p DatadogProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{}
}
