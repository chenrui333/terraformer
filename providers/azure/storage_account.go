// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/storage/armstorage/v4"
	"github.com/chenrui333/terraformer/terraformutils"
)

type StorageAccountGenerator struct {
	AzureService
}

func (g *StorageAccountGenerator) InitResources() error {
	ctx := context.Background()
	subscriptionID := g.Args["config"].(providerConfig).SubscriptionID
	credential := g.Args["credential"].(azcore.TokenCredential)
	clientOptions := g.Args["clientOptions"].(*arm.ClientOptions)

	accountsClient, err := armstorage.NewAccountsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}

	var accounts []*armstorage.Account
	if rg := g.Args["resource_group"].(string); rg != "" {
		pager := accountsClient.NewListByResourceGroupPager(rg, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			accounts = append(accounts, page.Value...)
		}
	} else {
		pager := accountsClient.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			accounts = append(accounts, page.Value...)
		}
	}

	accounts, err = unmanaged(&g.AzureService, accounts, func(r *armstorage.Account) *string { return r.ID }, "storage_account")
	if err != nil {
		return err
	}
	var resources []terraformutils.Resource
	for _, account := range accounts {
		resources = append(resources, terraformutils.NewSimpleResource(
			*account.ID,
			*account.Name,
			"azurerm_storage_account",
			"azurerm",
			[]string{}))
	}
	g.Resources = resources
	return nil
}

// PostConvertHook leaves out the retention of a change feed without a limit,
// and the deprecated form of a setting that AzureRM reads twice.
func (g *StorageAccountGenerator) PostConvertHook() error {
	g.OmitZero("azurerm_storage_account", "blob_properties.change_feed_retention_in_days")
	for _, r := range g.Resources {
		if access, _ := r.Item["public_network_access"].(string); access != "" {
			delete(r.Item, "public_network_access_enabled")
		}
	}
	return nil
}
