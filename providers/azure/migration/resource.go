// SPDX-License-Identifier: Apache-2.0

// Package migration keeps AzureRM migration checks independent of the Azure SDK.
package migration

import (
	"fmt"
	"strings"
)

// CheckResource accepts a managed resource type or a typed filter, not a CLI selector.
func CheckResource(name string) error {
	kind := strings.TrimPrefix(name, "azurerm_")
	var replacement string
	switch kind {
	case "mariadb_server", "mariadb_database", "mariadb_configuration", "mariadb_firewall_rule", "mariadb_virtual_network_rule",
		"mysql_server", "mysql_database", "mysql_configuration", "mysql_firewall_rule", "mysql_virtual_network_rule",
		"postgresql_server", "postgresql_database", "postgresql_configuration", "postgresql_firewall_rule", "postgresql_virtual_network_rule":
		return fmt.Errorf("retired Azure database type %q; keep the old plan and regenerate with terraformer plan azure without retired filters in a new directory (--path-output or a new --path-pattern); database now discovers only Azure SQL", name)
	case "app_service":
		replacement = "linux_web_app or windows_web_app"
	case "network_packet_capture":
		replacement = "virtual_machine_packet_capture or virtual_machine_scale_set_packet_capture"
	case "sql_active_directory_administrator":
		replacement = "mssql_server (inline azuread_administrator)"
	case "sql_elasticpool", "sql_failover_group", "sql_virtual_network_rule", "sql_server", "sql_database", "sql_firewall_rule":
		replacement = "ms" + kind
	case "data_factory_integration_runtime_managed":
		replacement = "data_factory_integration_runtime_azure or data_factory_integration_runtime_azure_ssis"
	default:
		return nil
	}
	return fmt.Errorf("obsolete AzureRM type %q; use %s and regenerate with terraformer plan azure in a new directory (--path-output or a new --path-pattern); reconcile existing state separately", name, replacement)
}
