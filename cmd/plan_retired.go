// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

// These selectors and types are no longer safe in saved inventories. Check
// the group and each row separately: editable plans can regroup old objects.
func (plan *ImportPlan) checkRetiredName(name string) error {
	kind := strings.TrimPrefix(name, plan.Provider+"_")
	var reason string
	switch plan.Provider {
	case "cloudflare":
		switch kind {
		case "filter", "firewall_rule", "rate_limit":
			reason = "Cloudflare ended its API on June 15, 2025; import these rules as cloudflare_ruleset with --resources=ruleset"
		}
	case "github":
		if kind == "organization_projects" || kind == "organization_project" {
			reason = "GitHub removed Projects (classic); github_organization_project cannot read Projects V2"
		}
	case "gitlab":
		switch kind {
		case "group_variable", "project_variable", "project_value":
			reason = "CI variable values are hidden or sensitive; secure old files and rotate exposed credentials"
		}
	case "keycloak":
		if kind == "openid_script_protocol_mapper" {
			reason = "the Keycloak provider no longer manages script protocol mappers"
		}
	case "ibm":
		switch kind {
		case "certificate_manager", "certificate_manager_import", "certificate_manager_order", "cloud_logdna", "cloud_atracker",
			"function", "function_action", "function_package", "function_trigger", "function_rule":
			reason = "the IBM Cloud integration was retired"
		case "is_vpc_route":
			reason = "discover routes through ibm_is_vpc_routing_table instead"
		case "is_instance_action", "tg_route_report":
			reason = "operations and reports are not durable infrastructure"
		case "is_vpn_gateway_connection", "is_vpn_gateway_connections":
			reason = "VPN connections require a private key; secure old files and rotate exposed keys"
		}
	case "vault":
		switch kind {
		case "generic_secret", "cert_auth_backend_role", "okta_auth_backend_user":
			reason = "the resource exposes secret payloads or lacks a supported importer"
		}
	case "okta":
		if kind == "inline_hook" {
			reason = "inline hooks cannot be recovered from event hook state"
		}
	case "rabbitmq":
		switch kind {
		case "users", "user", "shovels", "shovel":
			reason = "user passwords and shovel URIs cannot be imported safely"
		}
	case "tencentcloud":
		switch kind {
		case "elasticsearch", "elasticsearch_instance", "tcaplus", "tcaplus_cluster":
			reason = "the provider requires a password that discovery cannot recover"
		}
	}
	if reason == "" {
		return nil
	}
	return fmt.Errorf("%s: retired %s: %s; regenerate without this selection in a new output directory", plan.Provider, name, reason)
}

// checkCredentials applies the rules of an import, because a saved plan can be
// edited or come from another build of the same version.
func (plan *ImportPlan) checkCredentials() error {
	var filters []terraformutils.ResourceFilter
	for _, raw := range plan.Options.Filter {
		// Discovery and checkSelectors report invalid filters. Without them,
		// the check accepts less.
		if parsed, err := terraformutils.ParseFilter(raw); err == nil {
			filters = append(filters, parsed...)
		}
	}
	types := map[string]bool(nil)
	if len(filters) != 0 {
		types = terraformutils.ResourceTypes(slices.Collect(maps.Values(plan.ImportedResource))...)
	}
	if err := terraformutils.CheckFilters(plan.Provider, filters, types); err != nil {
		return err
	}
	return terraformutils.CheckCredentials(plan.ImportedResource, filters)
}

func checkSavedRow(r *terraformutils.Resource) error {
	kind := r.InstanceInfo.Type
	if strings.HasPrefix(kind, "panos_") {
		// V1 has no location. Its IDs are names, not an encoded JSON object.
		var identity map[string]any
		if r.InstanceState != nil {
			if data, err := base64.StdEncoding.DecodeString(r.InstanceState.ID); err == nil {
				_ = json.Unmarshal(data, &identity)
			}
		}
		if identity != nil || hasSavedValue(r, "location") {
			return fmt.Errorf("%s: v2 objects require a fresh import with --panos-v2; saved plans require v1", kind)
		}
	}
	switch kind {
	case "azurerm_storage_container":
		if r.InstanceState != nil && strings.HasPrefix(strings.ToLower(r.InstanceState.ID), "https://") {
			return fmt.Errorf("%s now uses an ARM resource ID; regenerate the plan instead of renaming state", kind)
		}
	case "vault_ad_secret_backend", "vault_rabbitmq_secret_backend", "vault_pki_secret_backend", "vault_ad_secret_backend_role":
		return fmt.Errorf("%s changed ownership; regenerate the plan for the mount or AD role and reconcile old state", kind)
	}
	return nil
}

func hasSavedValue(r *terraformutils.Resource, field string) bool {
	for _, values := range []map[string]any{r.Item, r.AdditionalFields} {
		if v := values[field]; v != nil && v != "" {
			return true
		}
	}
	s := r.InstanceState
	if s == nil {
		return false
	}
	if s.Attributes[field] != "" {
		return true
	}
	if len(s.TypedAttributes) == 0 {
		return false
	}
	var attrs map[string]json.RawMessage
	if json.Unmarshal(s.TypedAttributes, &attrs) != nil {
		return true
	}
	switch string(attrs[field]) {
	case "", "null", `""`:
		return false
	}
	return true
}
