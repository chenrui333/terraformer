// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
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
		{"tencentcloud", "tencentcloud_gaap_certificate"},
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

// Each rule for credentials must also hold for a plan that someone edited, or
// that another build of the same version wrote.
func TestPlansCannotPublishCredentials(t *testing.T) {
	for _, tc := range credentialtest.RuleCases(t) {
		for form, r := range tc.Resources(t) {
			t.Run(tc.Name+" in "+form, func(t *testing.T) {
				if !tc.Skipped && !tc.Cleared { // as the hooks leave it for publication
					terraformutils.EscapeResourceLiterals([]terraformutils.Resource{r})
				}
				for _, filter := range []string{"", r.ServiceName() + "='" + r.InstanceState.ID + "'"} {
					provider, plan, dir := replayFixture(t)
					provider.name, plan.Provider = r.Provider, r.Provider
					plan.ImportedResource["svc"] = []terraformutils.Resource{r}
					if filter != "" {
						plan.Options.Filter = []string{filter}
					}
					plan.Version = version.Version
					if r.Provider == "aws" {
						plan.VerifiedScope = strings.Repeat("a", 64)
					}
					refused := tc.Cleared || tc.Skipped && (!tc.OnRequest || filter == "")
					check := func(step string, err error) {
						t.Helper()
						credential := err != nil && slices.ContainsFunc([]string{
							"cannot publish", "the key itself", "require a fresh import with --panos-v2",
						}, func(message string) bool { return strings.Contains(err.Error(), message) })
						if credential != refused || err != nil && strings.Contains(err.Error(), credentialtest.Canary) {
							t.Errorf("%s with filter %q: %v, want a refusal %t", step, filter, err, refused)
						}
					}
					_, err := LoadPlanfile(writeReplayPlan(t, *plan))
					check("load", err)
					check("export", ExportPlanFile(plan, dir, "plan.json"))
					check("replay", ImportFromPlan(provider, plan))
					plan.Version = "" // as in an import that is not saved
					check("import", ImportFromPlan(provider, plan))
					if refused {
						if _, err := os.Stat(dir); !os.IsNotExist(err) {
							t.Errorf("wrote output: %v", err)
						}
					}
				}
			})
		}
	}
}

// A build with few providers, or a Go caller with an own provider, does not know
// the syntax of each filter. That is no reason to refuse a plan.
func TestPlanFiltersWithoutTheirProvider(t *testing.T) {
	registered := providers
	defer func() { providers = registered }()
	providers = nil
	for filter, refused := range map[string]bool{
		"acl=User:producer|*|Read|Allow|Group|orders;archive|Literal":                              false,
		"acl='User:producer|*|Read|Allow|Group|orders|Literal'":                                    false,
		"acl='User:producer|*|Read|Allow|Group|https://user:canary-password@example.test|Literal'": true,
	} {
		_, plan, dir := replayFixture(t)
		plan.Version, plan.Provider, plan.Args = version.Version, "kafka", []string{`{"BootstrapServers":["broker:9092"]}`}
		plan.Options.Resources, plan.Options.Filter = []string{"acls"}, []string{filter}
		plan.ImportedResource = map[string][]terraformutils.Resource{"acls": nil}
		_, loaded := LoadPlanfile(writeReplayPlan(t, *plan))
		for step, err := range map[string]error{"load": loaded, "export": ExportPlanFile(plan, dir, "plan.json")} {
			if (err != nil) != refused || err != nil && (!strings.Contains(err.Error(), "a filter value has a credential") || strings.Contains(err.Error(), "canary")) {
				t.Errorf("%s %s: %v", step, filter, err)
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
