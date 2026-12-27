// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/sql/armsql"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type DatabasesGenerator struct {
	AzureService
}

var sqlKinds = []string{"mssql_server", "mssql_database", "mssql_elasticpool", "mssql_failover_group", "mssql_firewall_rule", "mssql_virtual_network_rule"}

func (g *DatabasesGenerator) getSQLServers() ([]*armsql.Server, error) {
	ctx := context.Background()
	subscriptionID, resourceGroup, credential, clientOptions := g.getClientArgs()

	client, err := armsql.NewServersClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	var servers []*armsql.Server
	if resourceGroup != "" {
		pager := client.NewListByResourceGroupPager(resourceGroup, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			servers = append(servers, page.Value...)
		}
	} else {
		pager := client.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			servers = append(servers, page.Value...)
		}
	}

	return unmanaged(&g.AzureService, servers, func(r *armsql.Server) *string { return r.ID }, g.selectedKinds(sqlKinds...)...)
}

func (g *DatabasesGenerator) createSQLServerResources(servers []*armsql.Server) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource

	for _, server := range servers {
		// AzureRM reads the Entra administrator inline. Do not synthesize a
		// password: SQL authentication credentials are write-only.
		resources = append(resources, terraformutils.NewSimpleResource(
			*server.ID, *server.Name, "azurerm_mssql_server", g.ProviderName, nil))
	}

	return resources, nil
}

func (g *DatabasesGenerator) createSQLDatabaseResources(servers []*armsql.Server) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, _, credential, clientOptions := g.getClientArgs()

	client, err := armsql.NewDatabasesClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	for _, server := range servers {
		id, err := ParseAzureResourceID(*server.ID)
		if err != nil {
			return nil, err
		}
		pager := client.NewListByServerPager(id.ResourceGroup, *server.Name, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, database := range page.Value {
				if strings.EqualFold(*database.Name, "master") {
					continue
				}
				resources = append(resources, terraformutils.NewSimpleResource(
					*database.ID,
					*database.Name+"-"+*server.Name,
					"azurerm_mssql_database",
					g.ProviderName,
					[]string{}))
			}
		}
	}
	return resources, nil
}

func (g *DatabasesGenerator) createSQLFirewallRuleResources(servers []*armsql.Server) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, _, credential, clientOptions := g.getClientArgs()

	client, err := armsql.NewFirewallRulesClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	for _, server := range servers {
		id, err := ParseAzureResourceID(*server.ID)
		if err != nil {
			return nil, err
		}
		pager := client.NewListByServerPager(id.ResourceGroup, *server.Name, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, rule := range page.Value {
				resources = append(resources, terraformutils.NewSimpleResource(
					*rule.ID,
					*rule.Name,
					"azurerm_mssql_firewall_rule",
					g.ProviderName,
					[]string{}))
			}
		}
	}
	return resources, nil
}

func (g *DatabasesGenerator) createSQLVirtualNetworkRuleResources(servers []*armsql.Server) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, _, credential, clientOptions := g.getClientArgs()

	client, err := armsql.NewVirtualNetworkRulesClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	for _, server := range servers {
		id, err := ParseAzureResourceID(*server.ID)
		if err != nil {
			return nil, err
		}
		pager := client.NewListByServerPager(id.ResourceGroup, *server.Name, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, rule := range page.Value {
				if rule.Properties != nil && rule.Properties.State != nil && *rule.Properties.State != armsql.VirtualNetworkRuleStateReady {
					g.countSQLState("azurerm_mssql_virtual_network_rule", rule.ID, *rule.Properties.State == armsql.VirtualNetworkRuleStateDeleting)
					continue
				}
				resources = append(resources, terraformutils.NewSimpleResource(
					*rule.ID,
					*server.Name+"_"+*rule.Name,
					"azurerm_mssql_virtual_network_rule",
					g.ProviderName,
					[]string{}))
			}
		}
	}
	return resources, nil
}

func (g *DatabasesGenerator) countSQLState(resourceType string, id *string, deleting bool) {
	if id == nil {
		return
	}
	reason := importreport.ReasonNotReady
	if deleting {
		reason = importreport.ReasonDeleted
	}
	g.CountSkipped(reason, resourceType, *id)
}

func (g *DatabasesGenerator) createSQLElasticPoolResources(servers []*armsql.Server) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, _, credential, clientOptions := g.getClientArgs()

	client, err := armsql.NewElasticPoolsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	for _, server := range servers {
		id, err := ParseAzureResourceID(*server.ID)
		if err != nil {
			return nil, err
		}
		pager := client.NewListByServerPager(id.ResourceGroup, *server.Name, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, pool := range page.Value {
				if pool.Properties != nil && pool.Properties.State != nil && *pool.Properties.State != armsql.ElasticPoolStateReady {
					g.countSQLState("azurerm_mssql_elasticpool", pool.ID, false)
					continue
				}
				resource := terraformutils.NewSimpleResource(
					*pool.ID, *server.Name+"_"+*pool.Name, "azurerm_mssql_elasticpool", g.ProviderName, nil)
				// AzureRM reads both sizes, but configuration must pick one.
				resource.IgnoreKeys = []string{"^max_size_gb$"}
				resources = append(resources, resource)
			}
		}
	}
	return resources, nil
}

func (g *DatabasesGenerator) createSQLFailoverResources(servers []*armsql.Server) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, _, credential, clientOptions := g.getClientArgs()

	client, err := armsql.NewFailoverGroupsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	for _, server := range servers {
		id, err := ParseAzureResourceID(*server.ID)
		if err != nil {
			return nil, err
		}
		pager := client.NewListByServerPager(id.ResourceGroup, *server.Name, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, failoverGroup := range page.Value {
				// Both partners list the group; AzureRM requires the primary server ID.
				props := failoverGroup.Properties
				if props == nil || props.ReplicationRole == nil || *props.ReplicationRole != armsql.FailoverGroupReplicationRolePrimary {
					continue
				}
				resources = append(resources, terraformutils.NewSimpleResource(
					*failoverGroup.ID,
					*failoverGroup.Name,
					"azurerm_mssql_failover_group",
					g.ProviderName,
					[]string{}))
			}
		}
	}
	return resources, nil
}

func (g *DatabasesGenerator) InitResources() error {
	sqlServers, err := g.getSQLServers()
	if err != nil {
		return err
	}

	loaders := [...]struct {
		kind string
		load func([]*armsql.Server) ([]terraformutils.Resource, error)
	}{
		{"mssql_server", g.createSQLServerResources},
		{"mssql_database", g.createSQLDatabaseResources},
		{"mssql_elasticpool", g.createSQLElasticPoolResources},
		{"mssql_failover_group", g.createSQLFailoverResources},
		{"mssql_firewall_rule", g.createSQLFirewallRuleResources},
		{"mssql_virtual_network_rule", g.createSQLVirtualNetworkRuleResources},
	}
	for _, loader := range loaders {
		if !g.selectedType(loader.kind, sqlKinds...) {
			continue
		}
		resources, err := loader.load(sqlServers)
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)
	}

	return nil
}

// PostConvertHook leaves out the pause delay of databases that are not
// serverless and the grace period of a manual failover policy.
func (g *DatabasesGenerator) PostConvertHook() error {
	g.OmitZero("azurerm_mssql_database", "auto_pause_delay_in_minutes")
	g.OmitZero("azurerm_mssql_failover_group", "read_write_endpoint_failover_policy.grace_minutes")
	return nil
}
