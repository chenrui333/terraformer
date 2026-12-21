// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"net/netip"
	"regexp"
	"strings"
)

type postgresFlexibleGenerator struct {
	AzureService
}

type postgresServerProperties struct {
	State   string
	Network struct {
		PublicNetworkAccess string
	}
}

type postgresDatabaseProperties struct {
	Charset, Collation string
}

type postgresFirewallProperties struct {
	StartIPAddress, EndIPAddress string
}

var (
	postgresDatabaseName = regexp.MustCompile(`^[a-zA-Z_-][a-zA-Z0-9_-]{0,62}$`)
	postgresRuleName     = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
)

func (g *postgresFlexibleGenerator) InitResources() error {
	const database = "postgresql_flexible_server_database"
	const firewall = "postgresql_flexible_server_firewall_rule"
	api, err := g.inventory("Microsoft.DBforPostgreSQL/flexibleServers", "2026-10-01")
	if err != nil {
		return err
	}
	databases := g.selectedType(database, database, firewall)
	rules := g.selectedType(firewall, database, firewall)
	return walkARM(api, api.collection(api.group), func(server armItem[postgresServerProperties]) error {
		if server.Properties.State != "Ready" {
			return nil
		}
		dbPath := server.ID + "/databases"
		if databases && g.selectedCollection(database, dbPath) {
			err := walkARM(api, dbPath, func(db armItem[postgresDatabaseProperties]) error {
				switch strings.ToLower(db.Name) {
				case "postgres", "azure_maintenance", "azure_sys", "template0", "template1":
					return nil
				}
				if postgresDatabaseName.MatchString(db.Name) && db.Properties.Charset != "" && db.Properties.Collation != "" && g.selectedID(database, db.ID) {
					g.appendARM(database, db.ID, db.Name)
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		rulePath := server.ID + "/firewallRules"
		if !rules || server.Properties.Network.PublicNetworkAccess != "Enabled" || !g.selectedCollection(firewall, rulePath) {
			return nil
		}
		return walkARM(api, rulePath, func(rule armItem[postgresFirewallProperties]) error {
			start, err := netip.ParseAddr(rule.Properties.StartIPAddress)
			if err != nil || !start.Is4() {
				return nil
			}
			end, err := netip.ParseAddr(rule.Properties.EndIPAddress)
			if err == nil && end.Is4() && !end.Less(start) && postgresRuleName.MatchString(rule.Name) && g.selectedID(firewall, rule.ID) {
				g.appendARM(firewall, rule.ID, rule.Name)
			}
			return nil
		})
	})
}
