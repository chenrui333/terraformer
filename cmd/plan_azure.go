// SPDX-License-Identifier: Apache-2.0

package cmd

import "fmt"

// The database selector also contains Azure SQL. Match only the retired ARM
// server types and their children, never Flexible Server or Data Factory.
func validateAzurePlan(plan *ImportPlan) error {
	for _, resources := range plan.ImportedResource {
		for i := range resources {
			info := resources[i].InstanceInfo
			if info == nil {
				continue // validateResources reports incomplete rows.
			}
			switch info.Type {
			case "azurerm_mariadb_server", "azurerm_mariadb_database", "azurerm_mariadb_configuration",
				"azurerm_mariadb_firewall_rule", "azurerm_mariadb_virtual_network_rule",
				"azurerm_mysql_server", "azurerm_mysql_database", "azurerm_mysql_configuration",
				"azurerm_mysql_firewall_rule", "azurerm_mysql_virtual_network_rule",
				"azurerm_postgresql_server", "azurerm_postgresql_database", "azurerm_postgresql_configuration",
				"azurerm_postgresql_firewall_rule", "azurerm_postgresql_virtual_network_rule":
				return fmt.Errorf("plan contains retired Azure database resource %q; keep the old plan and regenerate with terraformer plan azure in a new directory (--path-output or a new --path-pattern); database now discovers only Azure SQL", info.Type)
			}
		}
	}
	return nil
}
