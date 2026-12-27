// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

func TestRetiredInventoryRows(t *testing.T) {
	for _, tc := range []struct{ provider, kind string }{
		{"azurerm", "azurerm_app_service"}, {"azurerm", "azurerm_sql_virtual_network_rule"},
		{"google", "google_compute_region_instance_group"}, {"google-beta", "google_compute_region_instance_group"},
		{"aws", "aws_chimesdkvoice_voice_profile_domain"}, {"aws", "aws_sagemaker_device_fleet"}, {"github", "github_organization_project"},
		{"gitlab", "gitlab_project_variable"}, {"gitlab", "gitlab_group_variable"},
		{"keycloak", "keycloak_openid_script_protocol_mapper"},
		{"ibm", "ibm_function_action"}, {"ibm", "ibm_is_vpc_route"}, {"ibm", "ibm_is_vpn_gateway_connection"},
		{"vault", "vault_generic_secret"}, {"vault", "vault_ad_secret_backend_role"}, {"vault", "vault_pki_secret_backend"},
		{"rabbitmq", "rabbitmq_user"}, {"rabbitmq", "rabbitmq_shovel"},
		{"tencentcloud", "tencentcloud_elasticsearch_instance"}, {"tencentcloud", "tencentcloud_tcaplus_cluster"},
		{"okta", "okta_inline_hook"}, {"aws", "aws_appsync_api_key"},
		{"cloudflare", "cloudflare_filter"}, {"cloudflare", "cloudflare_firewall_rule"}, {"cloudflare", "cloudflare_rate_limit"},
	} {
		row := terraformutils.NewSimpleResource("private-id", "item", tc.kind, tc.provider, nil)
		for _, revision := range []string{"0.13.20", version.Version} {
			plan := ImportPlan{Provider: tc.provider, Version: revision, ImportedResource: map[string][]terraformutils.Resource{"other": {row}}}
			_, err := LoadPlanfile(writeReplayPlan(t, plan))
			if err == nil || strings.Contains(err.Error(), "private-id") || strings.Contains(err.Error(), "version did not match") || !strings.Contains(strings.ToLower(err.Error()), "regenerate") {
				t.Errorf("%s %s: missing safe migration guidance: %v", tc.kind, revision, err)
			}
		}
	}
}

func TestPlanCredentialSurfaces(t *testing.T) {
	for _, tc := range []struct{ provider, kind, attr string }{
		{"gitlab", "gitlab_project", "runners_token"}, {"gitlab", "gitlab_group", "runners_token"},
		{"tencentcloud", "tencentcloud_mysql_instance", "root_password"}, {"tencentcloud", "tencentcloud_mongodb_instance", "password"},
	} {
		for _, field := range []string{"flat", "typed", "item", "additional", "clean"} {
			r := terraformutils.NewSimpleResource("1", "item", tc.kind, tc.provider, nil)
			const value = "not-for-output"
			switch field {
			case "flat":
				r.InstanceState.Attributes[tc.attr] = value
			case "typed":
				r.InstanceState.SetTypedAttributes([]byte(`{"` + tc.attr + `":"` + value + `"}`))
			case "item":
				r.Item = map[string]any{tc.attr: value}
			case "additional":
				r.AdditionalFields[tc.attr] = value
			case "clean":
				r.InstanceState.SetTypedAttributes([]byte(`{"` + tc.attr + `":null}`))
			}
			plan := ImportPlan{Provider: tc.provider, ImportedResource: map[string][]terraformutils.Resource{"other": {r}}}
			err := plan.checkSelectors()
			if (err == nil) != (field == "clean") || (err != nil && strings.Contains(err.Error(), value)) {
				t.Errorf("%s/%s: unexpected credential decision: %v", tc.kind, field, err)
			}
		}
	}
}

func TestStorageContainerPlanMigration(t *testing.T) {
	row := terraformutils.NewSimpleResource("https://example.blob.core.windows.net/container", "item", "azurerm_storage_container", "azurerm", nil)
	plan := ImportPlan{Provider: "azurerm", Options: ImportOptions{Resources: []string{"app_service", "storage_container"}}, ImportedResource: map[string][]terraformutils.Resource{"storage_container": {row}}}
	if err := plan.checkSelectors(); err == nil || !strings.Contains(err.Error(), "ARM") {
		t.Fatalf("missing legacy ARM migration: %v", err)
	}
	row.InstanceState.ID = "/subscriptions/sub/resourceGroups/g/providers/Microsoft.Storage/storageAccounts/a/blobServices/default/containers/container"
	if err := plan.checkSelectors(); err != nil {
		t.Fatal(err)
	}
}

func TestRetiredSelectorAliases(t *testing.T) {
	for _, tc := range []struct{ provider, selector, retained string }{
		{"aws", "lex", "aws_lexv2models_bot"},
		{"aws", "chimesdkvoice_voice_profile_domain", "aws_chimesdkvoice_sip_media_application"},
		{"aws", "sagemaker_device_fleet", "aws_sagemaker_domain"},
		{"github", "organization_projects", "organization"},
		{"google-beta", "regionInstanceGroups", "regionInstanceGroupManagers"},
		{"okta", "okta_inline_hook", "okta_event_hook"},
		{"vault", "generic_secret", "ad_secret_backend_role"},
		{"ibm", "ibm_cloud_logdna", "ibm_resource_instance"},
		{"rabbitmq", "users", "vhosts"},
		{"tencentcloud", "tcaplus", "mysql"},
	} {
		plan := ImportPlan{Provider: tc.provider, Options: ImportOptions{Resources: []string{tc.selector}}}
		if plan.checkSelectors() == nil {
			t.Errorf("accepted %s", tc.selector)
		}
		plan.Options.Resources = []string{tc.retained}
		plan.Options.Filter = []string{tc.retained + "=id"}
		if err := plan.checkSelectors(); err != nil {
			t.Errorf("rejected %s: %v", tc.retained, err)
		}
		plan.Options.Filter = []string{tc.selector + "=private-id"}
		if err := plan.checkSelectors(); err == nil || strings.Contains(err.Error(), "private-id") {
			t.Errorf("unsafe filter diagnostic for %s: %v", tc.selector, err)
		}
	}
}
