// SPDX-License-Identifier: Apache-2.0

// Package retired names the services and resource types that Terraformer no
// longer imports, without loading a provider SDK. Imports, saved plans and
// upgrade reviews share it.
package retired

import (
	"fmt"
	"strings"
)

// Name refuses selectors and types that are no longer safe in saved inventories.
// Check the group and each row separately: editable plans can regroup old objects.
func Name(provider, name string) error {
	kind := strings.TrimPrefix(name, provider+"_")
	var reason string
	switch provider {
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
	return fmt.Errorf("%s: retired %s: %s; regenerate without this selection in a new output directory", provider, name, reason)
}
