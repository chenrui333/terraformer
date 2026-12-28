// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/storage/armstorage/v4"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
)

type StorageContainerGenerator struct {
	AzureService
	// Set when exact blob URLs already select the accounts to read.
	exactAccounts bool
}

func NewStorageContainerGenerator(subscriptionID string, credential azcore.TokenCredential, clientOptions *arm.ClientOptions, rg string) *StorageContainerGenerator {
	storageContainerGenerator := new(StorageContainerGenerator)
	storageContainerGenerator.Args = map[string]interface{}{}
	storageContainerGenerator.Args["config"] = providerConfig{SubscriptionID: subscriptionID}
	storageContainerGenerator.Args["credential"] = credential
	storageContainerGenerator.Args["clientOptions"] = clientOptions
	storageContainerGenerator.Args["resource_group"] = rg

	return storageContainerGenerator
}

// The SDK's ARM parser omits empty segments. Require the complete inventory
// shape so a missing name or an extra trailing slash cannot select nothing.
var storageContainerID = lazyregexp.New(`^/subscriptions/[^/?#]+/resourceGroups/[^/?#]+/providers/Microsoft\.Storage/storageAccounts/[a-z0-9]+/blobServices/default/containers/(\$root|[a-z0-9-]{3,63})$`)

func legacyContainerURL(id string) bool {
	u, err := url.Parse(id)
	if err != nil || !strings.Contains(strings.ToLower(u.Hostname()), ".blob.") {
		return false
	}
	// A global filter can also contain current blob IDs: only the old
	// container form has a single path segment.
	return !strings.Contains(strings.Trim(u.Path, "/"), "/")
}

func (g *StorageContainerGenerator) ParseFilters(raw []string) error {
	if err := g.AzureService.ParseFilters(raw); err != nil {
		return err
	}
	for i := range g.Filter {
		f := &g.Filter[i]
		if f.ServiceName == "azurerm_storage_container" {
			f.ServiceName = "storage_container"
		}
		if f.FieldPath != "id" || !f.IsApplicable("storage_container") {
			continue
		}
		for _, id := range f.AcceptableValues {
			containerPath := strings.HasPrefix(id, "/subscriptions/") && strings.Contains(id, "/blobServices/default/containers")
			if f.ServiceName == "" && !containerPath && !legacyContainerURL(id) {
				continue
			}
			if !storageContainerID.MatchString(id) {
				return fmt.Errorf("storage_container filters require a full ARM container ID instead of a URL; regenerate the plan in a new directory")
			}
		}
	}
	return nil
}

func (g *StorageContainerGenerator) containerAccountSelected(account *armstorage.Account) bool {
	for _, filter := range g.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable("storage_container") {
			continue
		}
		matched := false
		for _, id := range filter.AcceptableValues {
			parent, _, ok := strings.Cut(id, "/blobServices/default/containers/")
			if ok && strings.EqualFold(parent, *account.ID) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func (g StorageContainerGenerator) ListBlobContainers() ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	err := g.walkContainers(context.Background(), g.containerAccountSelected, func(account *armstorage.Account, container *armstorage.ListContainerItem) error {
		if *container.Name == "$root" {
			selected := false
			for _, filter := range g.Filter {
				if filter.FieldPath == "id" && filter.IsApplicable("storage_container") && slices.Contains(filter.AcceptableValues, *container.ID) {
					selected = true
					break
				}
			}
			if !selected {
				return nil
			}
		}
		resources = append(resources, terraformutils.NewResource(
			*container.ID, *account.Name+"_"+*container.Name, "azurerm_storage_container", "azurerm",
			map[string]string{"storage_account_id": *account.ID, "name": *container.Name}, nil, nil))
		return nil
	})
	return resources, err
}

func (g *StorageContainerGenerator) walkContainers(ctx context.Context, selected func(*armstorage.Account) bool, visit func(*armstorage.Account, *armstorage.ListContainerItem) error) error {
	subscriptionID, _, credential, clientOptions := g.getClientArgs()
	client, err := armstorage.NewBlobContainersClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}
	accounts, err := g.getStorageAccounts()
	if err != nil {
		return err
	}

	for _, account := range accounts {
		if account.Kind != nil && *account.Kind == armstorage.KindFileStorage {
			continue
		}
		if !selected(account) {
			continue
		}
		id, err := ParseAzureResourceID(*account.ID)
		if err != nil {
			return err
		}
		pager := client.NewListPager(id.ResourceGroup, *account.Name, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			for _, container := range page.Value {
				// $root can be customer-created. Keep service-managed reserved
				// containers out of discovery even when a filter names them.
				if strings.HasPrefix(*container.Name, "$") && *container.Name != "$root" {
					continue
				}
				if err := visit(account, container); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *StorageContainerGenerator) getStorageAccounts() ([]*armstorage.Account, error) {
	ctx := context.Background()
	subscriptionID := g.Args["config"].(providerConfig).SubscriptionID
	credential := g.Args["credential"].(azcore.TokenCredential)
	clientOptions := g.Args["clientOptions"].(*arm.ClientOptions)

	accountsClient, err := armstorage.NewAccountsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	var accounts []*armstorage.Account
	if rg := g.Args["resource_group"].(string); rg != "" {
		pager := accountsClient.NewListByResourceGroupPager(rg, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			accounts = append(accounts, page.Value...)
		}
	} else {
		pager := accountsClient.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			accounts = append(accounts, page.Value...)
		}
	}

	if g.exactAccounts {
		return accounts, nil
	}
	return unmanaged(&g.AzureService, accounts, func(r *armstorage.Account) *string { return r.ID }, "storage_container")
}

func (g *StorageContainerGenerator) InitResources() error {
	storageAccounts, err := g.ListBlobContainers()
	if err != nil {
		return err
	}

	g.Resources = storageAccounts

	return nil
}

// PostConvertHook leaves out whether a scope can be overridden if the container
// has no encryption scope. AzureRM reads true, but accepts it only with a scope.
func (g *StorageContainerGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "azurerm_storage_container" && r.Item["default_encryption_scope"] == nil {
			delete(r.Item, "encryption_scope_override_enabled")
		}
	}
	return nil
}
