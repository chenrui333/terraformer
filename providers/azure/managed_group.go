// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"log"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources/v4"
)

// managedGroups returns the resource groups owned by another Azure resource,
// such as the MC_* node group of an AKS cluster. The group's managedBy field
// is authoritative; node group names can be customized. Selecting one group
// with -R is a deliberate choice, so nothing is excluded then.
func (az *AzureService) managedGroups() (map[string]bool, error) {
	subscriptionID, resourceGroup, credential, clientOptions := az.getClientArgs()
	if resourceGroup != "" {
		return nil, nil
	}
	client, err := armresources.NewResourceGroupsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}
	managed := make(map[string]bool)
	pager := client.NewListPager(nil)
	for pager.More() {
		page, err := pager.NextPage(context.Background())
		if err != nil {
			return nil, err
		}
		for _, group := range page.Value {
			if group.Name != nil && group.ManagedBy != nil && *group.ManagedBy != "" {
				managed[strings.ToLower(*group.Name)] = true
			}
		}
	}
	return managed, nil
}

// skipManaged excludes a resource in a managed group unless its exact ID, or
// that of one of its children, is selected.
func (az *AzureService) skipManaged(managed map[string]bool, id, group string) bool {
	if !managed[strings.ToLower(group)] {
		return false
	}
	for _, f := range az.Filter {
		if f.FieldPath != "id" {
			continue
		}
		for _, value := range f.AcceptableValues {
			if strings.HasPrefix(strings.ToLower(value)+"/", strings.ToLower(id)+"/") {
				return false
			}
		}
	}
	log.Printf("Skipping %s: resource group %s is managed by another Azure resource; select it with -R or an exact ID", armLabel(id), group)
	return true
}
