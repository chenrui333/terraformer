// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"strings"
)

// The database selector also contains Azure SQL. Match only the retired ARM
// server types and their children, never Flexible Server or Data Factory.
func checkAzurePlanResource(name string) error {
	switch strings.TrimPrefix(name, "azurerm_") {
	case "mariadb_server", "mariadb_database", "mariadb_configuration", "mariadb_firewall_rule", "mariadb_virtual_network_rule",
		"mysql_server", "mysql_database", "mysql_configuration", "mysql_firewall_rule", "mysql_virtual_network_rule",
		"postgresql_server", "postgresql_database", "postgresql_configuration", "postgresql_firewall_rule", "postgresql_virtual_network_rule":
		return fmt.Errorf("retired Azure database type %q; keep the old plan and regenerate with terraformer plan azure without retired filters in a new directory (--path-output or a new --path-pattern); database now discovers only Azure SQL", name)
	}
	return nil
}
