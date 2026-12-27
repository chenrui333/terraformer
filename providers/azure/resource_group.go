// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"log"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources/v4"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type ResourceGroupGenerator struct {
	AzureService
}

func (g *ResourceGroupGenerator) InitResources() error {
	subscriptionID, rg, credential, clientOptions := g.getClientArgs()
	if rg != "" {
		client, err := armresources.NewResourceGroupsClient(subscriptionID, credential, clientOptions)
		if err != nil {
			return err
		}
		group, err := client.Get(context.Background(), rg, nil)
		if err != nil {
			return err
		}
		g.Resources = []terraformutils.Resource{
			terraformutils.NewSimpleResource(
				*group.ID,
				*group.Name,
				"azurerm_resource_group",
				"azurerm",
				[]string{}),
		}
		return nil
	}

	groups, err := g.listGroups()
	if err != nil {
		return err
	}
	var resources []terraformutils.Resource
	for _, group := range groups {
		if managedByAzure(group.ManagedBy) && !g.selectsManagedGroup(*group.ID) {
			log.Printf("Skipping resource group %s: another Azure resource manages it; select it with -R or an exact ID", *group.Name)
			g.CountSkipped(importreport.ReasonProviderManaged, "azurerm_resource_group", *group.ID)
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			*group.ID,
			*group.Name,
			"azurerm_resource_group",
			"azurerm",
			[]string{}))
	}
	g.Resources = resources
	return nil
}
