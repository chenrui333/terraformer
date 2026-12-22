// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"log"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources/v4"
	"github.com/chenrui333/terraformer/terraformutils"
)

// managedGroups returns the resource groups owned by another Azure resource,
// such as the MC_* node group of an AKS cluster. The group's managedBy field
// is authoritative; node group names can be customized. Selecting one group
// with -R is a deliberate choice, so nothing is excluded then.
func (az *AzureService) managedGroups() (map[string]bool, error) {
	subscriptionID, resourceGroup, credential, clientOptions := az.getClientArgs()
	if resourceGroup != "" || az.managed != nil {
		return az.managed, nil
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
	az.managed = managed
	return managed, nil
}

// skipManaged reports whether an object is in a managed group, unless its
// exact ID, or that of one of its children, is selected. It lists the groups
// only for the first object that needs them.
func (az *AzureService) skipManaged(id string) (bool, error) {
	parts := strings.Split(id, "/")
	if len(parts) < 5 || !strings.EqualFold(parts[3], "resourceGroups") {
		return false, nil
	}
	for _, f := range az.Filter {
		if f.FieldPath != "id" {
			continue
		}
		for _, value := range f.AcceptableValues {
			if strings.HasPrefix(strings.ToLower(value)+"/", strings.ToLower(id)+"/") {
				return false, nil
			}
		}
	}
	managed, err := az.managedGroups()
	if err != nil || !managed[strings.ToLower(parts[4])] {
		return false, err
	}
	log.Printf("Skipping %s: resource group %s is managed by another Azure resource; select it with -R or an exact ID", armLabel(id), parts[4])
	return true, nil
}

// unmanaged drops the listed objects that skipManaged excludes.
func unmanaged[T any](az *AzureService, items []*T, id func(*T) *string) ([]*T, error) {
	kept := items[:0]
	for _, item := range items {
		if value := id(item); value != nil {
			skip, err := az.skipManaged(*value)
			if err != nil {
				return nil, err
			}
			if skip {
				continue
			}
		}
		kept = append(kept, item)
	}
	return kept, nil
}

// selectsManagedGroup requires the ID of the group itself. Selecting an object
// inside a managed group does not select the group.
func (az *AzureService) selectsManagedGroup(id string) bool {
	return slices.ContainsFunc(az.Filter, func(f terraformutils.ResourceFilter) bool {
		return f.FieldPath == "id" && f.IsApplicable("resource_group") && slices.Contains(f.AcceptableValues, id)
	})
}
