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
	databases, err := g.targets(api, database, "databases", database, firewall)
	if err != nil {
		return err
	}
	rules, err := g.targets(api, firewall, "firewallRules", database, firewall)
	if err != nil {
		return err
	}
	return walkARM(api, api.collection(api.group), parentIDs(databases, rules), func(server armItem[postgresServerProperties]) error {
		if server.Properties.State != "Ready" {
			return nil
		}
		err := walkARM(api, server.ID+"/databases", databases.children(server.ID), func(db armItem[postgresDatabaseProperties]) error {
			switch strings.ToLower(db.Name) {
			case "postgres", "azure_maintenance", "azure_sys", "template0", "template1":
				return nil
			}
			if postgresDatabaseName.MatchString(db.Name) && db.Properties.Charset != "" && db.Properties.Collation != "" {
				g.appendARM(database, db.ID, db.Name)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if server.Properties.Network.PublicNetworkAccess != "Enabled" {
			return nil
		}
		return walkARM(api, server.ID+"/firewallRules", rules.children(server.ID), func(rule armItem[postgresFirewallProperties]) error {
			start, startErr := netip.ParseAddr(rule.Properties.StartIPAddress)
			end, endErr := netip.ParseAddr(rule.Properties.EndIPAddress)
			if startErr == nil && endErr == nil && start.Is4() && end.Is4() && !end.Less(start) && postgresRuleName.MatchString(rule.Name) {
				g.appendARM(firewall, rule.ID, rule.Name)
			}
			return nil
		})
	})
}
