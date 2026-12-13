// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/sql/armsql"
	"github.com/chenrui333/terraformer/terraformutils"
)

type DatabasesGenerator struct {
	AzureService
}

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

	return servers, nil
}

func (g *DatabasesGenerator) createSQLServerResources(servers []*armsql.Server) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource

	for _, server := range servers {
		resources = append(resources, terraformutils.NewResource(
			*server.ID,
			*server.Name,
			"azurerm_mssql_server",
			g.ProviderName,
			map[string]string{},
			[]string{},
			map[string]interface{}{
				"administrator_login_password": "",
			}))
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
				resources = append(resources, terraformutils.NewSimpleResource(
					*rule.ID,
					*rule.Name,
					"azurerm_sql_virtual_network_rule",
					g.ProviderName,
					[]string{}))
			}
		}
	}
	return resources, nil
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
				resources = append(resources, terraformutils.NewSimpleResource(
					*pool.ID,
					*pool.Name,
					"azurerm_sql_elasticpool",
					g.ProviderName,
					[]string{}))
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
				resources = append(resources, terraformutils.NewSimpleResource(
					*failoverGroup.ID,
					*failoverGroup.Name,
					"azurerm_sql_failover_group",
					g.ProviderName,
					[]string{}))
			}
		}
	}
	return resources, nil
}

func (g *DatabasesGenerator) createSQLADAdministratorResources(servers []*armsql.Server) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, _, credential, clientOptions := g.getClientArgs()

	client, err := armsql.NewServerAzureADAdministratorsClient(subscriptionID, credential, clientOptions)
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
			for _, administrator := range page.Value {
				resources = append(resources, terraformutils.NewSimpleResource(
					*administrator.ID,
					*administrator.Name,
					"azurerm_sql_active_directory_administrator",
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

	sqlFunctions := []func([]*armsql.Server) ([]terraformutils.Resource, error){
		g.createSQLServerResources,
		g.createSQLDatabaseResources,
		g.createSQLADAdministratorResources,
		g.createSQLElasticPoolResources,
		g.createSQLFailoverResources,
		g.createSQLFirewallRuleResources,
		g.createSQLVirtualNetworkRuleResources,
	}

	for _, f := range sqlFunctions {
		resources, err := f(sqlServers)
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)
	}

	return nil
}
