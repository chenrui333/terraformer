// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources/v4"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// managedByAzure reports whether another Azure resource owns a group, such as
// the MC_* node group of an AKS cluster. Users can store any text in managedBy
// (azurerm_resource_group.managed_by), so only a resource ID counts.
func managedByAzure(managedBy *string) bool {
	return managedBy != nil && strings.HasPrefix(strings.ToLower(*managedBy), "/subscriptions/")
}

// listGroups reads every resource group in the subscription.
func (az *AzureService) listGroups() ([]*armresources.ResourceGroup, error) {
	subscriptionID, _, credential, clientOptions := az.getClientArgs()
	client, err := armresources.NewResourceGroupsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}
	return collect(context.Background(), client.NewListPager(nil), func(r armresources.ResourceGroupsClientListResponse) ([]*armresources.ResourceGroup, *string) {
		return r.Value, r.NextLink
	})
}

// managedGroups maps each group, in lower case, to whether Azure manages it.
// Selecting one group with -R is a deliberate choice, so the result is nil and
// nothing is excluded then.
func (az *AzureService) managedGroups() (map[string]bool, error) {
	if _, group, _, _ := az.getClientArgs(); group != "" || az.managed != nil {
		return az.managed, nil
	}
	groups, err := az.listGroups()
	if err != nil {
		return nil, err
	}
	managed := make(map[string]bool, len(groups))
	for _, group := range groups {
		if group.Name != nil {
			managed[strings.ToLower(*group.Name)] = managedByAzure(group.ManagedBy)
		}
	}
	az.managed = managed
	return managed, nil
}

// inManagedGroup fails for a group that the listing omitted: its owner is
// unknown, so its contents can be neither imported nor left out safely.
func inManagedGroup(managed map[string]bool, group string) (bool, error) {
	if managed == nil || group == "" {
		return false, nil
	}
	owned, ok := managed[strings.ToLower(group)]
	if !ok {
		return false, importreport.WithReason(importreport.ReasonIncompleteDiscovery, importreport.Guidance(fmt.Sprintf("resource group %q is missing from the resource group list; retry, or select it with -R", group)))
	}
	return owned, nil
}

// skipManaged reports whether to leave out an object and its children. It
// keeps an object if its exact ID, or that of a child, is selected. Otherwise
// it skips one that the ID filters exclude, without listing the groups, and one
// in a managed group. kinds are the types that the object and its children
// produce.
func (az *AzureService) skipManaged(id string, kinds ...string) (bool, error) {
	parts := strings.Split(id, "/")
	if len(parts) < 5 || !strings.EqualFold(parts[3], "resourceGroups") {
		return false, nil
	}
	var filters []terraformutils.ResourceFilter
	for _, f := range az.Filter {
		if f.FieldPath != "id" {
			continue
		}
		filters = append(filters, f)
		for _, value := range f.AcceptableValues {
			if strings.HasPrefix(strings.ToLower(value)+"/", strings.ToLower(id)+"/") {
				return false, nil
			}
		}
	}
	// No filter names this object, so the cleanup after discovery would drop
	// each of its types that has an ID filter.
	if !slices.ContainsFunc(kinds, func(kind string) bool {
		return !slices.ContainsFunc(filters, func(f terraformutils.ResourceFilter) bool { return f.IsApplicable(kind) })
	}) {
		// A child can have a data plane URL, which does not show its parent.
		return !slices.ContainsFunc(filters, func(f terraformutils.ResourceFilter) bool {
			return slices.ContainsFunc(f.AcceptableValues, func(value string) bool { return !strings.HasPrefix(value, "/") })
		}), nil
	}
	managed, err := az.managedGroups()
	if err != nil {
		return false, err
	}
	skip, err := inManagedGroup(managed, parts[4])
	if skip {
		log.Printf("Skipping %s: resource group %s is managed by another Azure resource; select it with -R or an exact ID", armLabel(id), parts[4])
		resourceType := "" // children of several types
		if len(kinds) == 1 {
			resourceType = "azurerm_" + kinds[0]
		}
		az.CountObjects(importreport.ReasonProviderManaged, resourceType, 1)
	}
	return skip, err
}

// selectedKinds keeps the members of a family that the typed filters select.
func (az *AzureService) selectedKinds(family ...string) []string {
	var kinds []string
	for _, kind := range family {
		if az.selectedType(kind, family...) {
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

// unmanaged drops the listed objects that skipManaged excludes.
func unmanaged[T any](az *AzureService, items []*T, id func(*T) *string, kinds ...string) ([]*T, error) {
	kept := items[:0]
	for _, item := range items {
		if value := id(item); value != nil {
			skip, err := az.skipManaged(*value, kinds...)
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
