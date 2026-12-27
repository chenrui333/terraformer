// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"net/netip"
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
	postgresDatabaseName = lazyregexp.New(`^[a-zA-Z_-][a-zA-Z0-9_-]{0,62}$`)
	postgresRuleName     = lazyregexp.New(`^[a-zA-Z0-9_-]{1,128}$`)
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
		if skip, err := g.skipManaged(server.ID, g.selectedKinds(database, firewall)...); skip || err != nil {
			return err
		}
		explicitDatabase, explicitRule := databases.explicit(server.ID), rules.explicit(server.ID)
		switch state := server.Properties.State; state {
		case "Ready":
		case "Stopped", "Disabled", "Inaccessible":
			return g.ineligibleChildren(importreport.ReasonNotReady, server.ID, "its state is "+state, explicitDatabase || explicitRule, g.selectedKinds(database, firewall)...)
		default: // Provisioning, starting, stopping, updating, dropping...
			return unsettledARM(server.ID)
		}
		err := walkARM(api, server.ID+"/databases", databases.children(server.ID), func(db armItem[postgresDatabaseProperties]) error {
			switch strings.ToLower(db.Name) {
			case "postgres", "azure_maintenance", "azure_sys", "template0", "template1":
				return g.ineligibleARM(importreport.ReasonProviderManaged, database, db.ID, "system database", explicitDatabase)
			}
			if !postgresDatabaseName.MatchString(db.Name) || db.Properties.Charset == "" || db.Properties.Collation == "" {
				return g.ineligibleARM(importreport.ReasonUnsupported, database, db.ID, "unsupported name or missing charset or collation", explicitDatabase)
			}
			g.appendARM(database, db.ID, db.Name)
			return nil
		})
		if err != nil {
			return err
		}
		if rules != nil && !explicitRule {
			return nil
		}
		if server.Properties.Network.PublicNetworkAccess != "Enabled" {
			return g.ineligibleChildren(importreport.ReasonUnavailable, server.ID+"/firewallRules", "public network access is disabled", explicitRule, firewall)
		}
		return walkARM(api, server.ID+"/firewallRules", rules.children(server.ID), func(rule armItem[postgresFirewallProperties]) error {
			start, startErr := netip.ParseAddr(rule.Properties.StartIPAddress)
			end, endErr := netip.ParseAddr(rule.Properties.EndIPAddress)
			if startErr != nil || endErr != nil || !start.Is4() || !end.Is4() || end.Less(start) || !postgresRuleName.MatchString(rule.Name) {
				return g.ineligibleARM(importreport.ReasonUnsupported, firewall, rule.ID, "unsupported name or IPv4 range", explicitRule)
			}
			g.appendARM(firewall, rule.ID, rule.Name)
			return nil
		})
	})
}
