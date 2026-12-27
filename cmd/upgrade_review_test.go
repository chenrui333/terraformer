// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/provideraddr"
	"github.com/chenrui333/terraformer/internal/retired"
)

// The upgrade review prints only types of providers in the shared list. A
// provider that is missing there would show up as an unlisted type.
func TestEveryProviderIsKnown(t *testing.T) {
	for _, p := range providers {
		name := strings.TrimSuffix(p.create().GetName(), "-beta")
		if !provideraddr.Known(name + "_type") {
			t.Errorf("internal/provideraddr does not know %s", name)
		}
	}
}

// The upgrade review and saved plans must agree on what is retired.
func TestRetiredTypesAgree(t *testing.T) {
	for _, tc := range []struct{ provider, kind string }{
		{"aws", "aws_sagemaker_device_fleet"}, {"aws", "aws_waf_rule"}, {"aws", "aws_vpc"}, {"azurerm", "azurerm_sql_server"}, {"azurerm", "azurerm_storage_account"},
		{"google", "google_compute_region_instance_group"}, {"cloudflare", "cloudflare_filter"}, {"cloudflare", "cloudflare_ruleset"},
		{"datadog", "datadog_integration_aws"}, {"fastly", "fastly_service_v1"}, {"honeycombio", "honeycombio_board"}, {"honeycombio", "honeycombio_flexible_board"},
		{"ionoscloud", "ionoscloud_mongo_user"}, {"logzio", "logzio_alert"}, {"octopusdeploy", "octopusdeploy_feed"}, {"okta", "okta_inline_hook"},
	} {
		plan := ImportPlan{Provider: tc.provider, Options: ImportOptions{Filter: []string{tc.kind + "=id"}}}
		if tc.kind == "honeycombio_board" || tc.kind == "logzio_alert" {
			plan.Options.Filter = nil // still valid in filters
			if retired.Resource(tc.kind) == nil {
				t.Errorf("%s is not retired", tc.kind)
			}
		}
		if err := plan.checkSelectors(); plan.Options.Filter != nil && (err != nil) != (retired.Resource(tc.kind) != nil) {
			t.Errorf("%s: plan %v, review %v", tc.kind, err, retired.Resource(tc.kind))
		}
	}
}
