// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources/v4"
	"github.com/chenrui333/terraformer/terraformutils"
)

// armShape rebuilds the static segments of a resource ID. ARM returns stored
// casing (Azure DNS lists "dnszones"), but AzureRM matches them exactly.
// The shape starts at the provider, with "*" for each name.
func armShape(id, shape string) (string, error) {
	parts := strings.Split(id, "/")
	want := append([]string{"", "subscriptions", "*", "resourceGroups", "*", "providers"}, strings.Split(shape, "/")...)
	if len(parts) != len(want) {
		return "", errors.New("unexpected ARM ID shape for " + shape)
	}
	for i, segment := range want {
		switch {
		case segment == "*" && parts[i] != "":
		case strings.EqualFold(segment, parts[i]):
			parts[i] = segment
		default:
			return "", errors.New("unexpected ARM ID shape for " + shape)
		}
	}
	return strings.Join(parts, "/"), nil
}

// Match filters against the rebuilt ID, whichever casing the user copied.
func (az *AzureService) shapeFilters(shape string, kinds ...string) {
	for _, f := range az.Filter {
		if f.FieldPath != "id" || !slices.Contains(kinds, f.ServiceName) {
			continue
		}
		for i, id := range f.AcceptableValues {
			if shaped, err := armShape(id, shape); err == nil {
				f.AcceptableValues[i] = shaped
			}
		}
	}
}

// collect reads each page before returning anything and rejects a server
// that repeats a continuation link.
func collect[R, T any](ctx context.Context, pager *runtime.Pager[R], page func(R) ([]*T, *string)) ([]*T, error) {
	var all []*T
	seen := make(map[string]bool)
	for pager.More() {
		response, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		items, next := page(response)
		all = append(all, items...)
		if next != nil && *next != "" {
			if seen[*next] {
				return nil, errors.New("repeated ARM continuation")
			}
			seen[*next] = true
		}
	}
	return all, nil
}

// wantsChildren reports whether listing a parent's children can produce a
// selected resource. Exact IDs below another parent cannot.
func (az *AzureService) wantsChildren(parent string, family []string, kinds ...string) bool {
	return slices.ContainsFunc(kinds, func(kind string) bool {
		if !az.selectedType(kind, family...) {
			return false
		}
		for _, f := range az.Filter {
			if f.FieldPath == "id" && f.IsApplicable(kind) && !slices.ContainsFunc(f.AcceptableValues, func(id string) bool {
				return len(id) > len(parent) && id[len(parent)] == '/' && strings.EqualFold(id[:len(parent)], parent)
			}) {
				return false
			}
		}
		return true
	})
}

func (az *AzureService) selectsExactly(kind, id string) bool {
	return slices.ContainsFunc(az.Filter, func(f terraformutils.ResourceFilter) bool {
		return f.FieldPath == "id" && f.ServiceName == kind && slices.Contains(f.AcceptableValues, id)
	})
}

// managedGroups finds resource groups whose contents belong to another Azure
// resource, such as the MC_ node group of an AKS cluster. Selecting a group
// with -R is an explicit decision to import from it.
type managedGroups map[string]bool

func (az *AzureService) managedGroups(ctx context.Context) (managedGroups, error) {
	subscription, group, credential, options := az.getClientArgs()
	if group != "" {
		return nil, nil
	}
	client, err := armresources.NewResourceGroupsClient(subscription, credential, options)
	if err != nil {
		return nil, err
	}
	groups, err := collect(ctx, client.NewListPager(nil), func(r armresources.ResourceGroupsClientListResponse) ([]*armresources.ResourceGroup, *string) {
		return r.Value, r.NextLink
	})
	if err != nil {
		return nil, err
	}
	managed := managedGroups{}
	for _, g := range groups {
		if g.ManagedBy != nil && *g.ManagedBy != "" {
			managed[strings.ToLower(*g.Name)] = true
		}
	}
	return managed, nil
}

func (m managedGroups) owns(id string) bool {
	parts := strings.SplitN(id, "/", 6)
	return len(parts) > 4 && strings.EqualFold(parts[3], "resourceGroups") && m[strings.ToLower(parts[4])]
}

// separateNames keeps one address per object. Two zones can each have a www
// record, and that used to stop the import. Names that are unique in this
// import keep their addresses.
func (az *AzureService) separateNames() {
	type address struct{ kind, name string }
	owners := make(map[address]map[string]bool)
	for _, r := range az.Resources {
		key := address{r.InstanceInfo.Type, r.ResourceName}
		if owners[key] == nil {
			owners[key] = make(map[string]bool)
		}
		owners[key][strings.ToLower(r.InstanceState.ID)] = true
	}
	for i := range az.Resources {
		r := &az.Resources[i]
		if len(owners[address{r.InstanceInfo.Type, r.ResourceName}]) > 1 {
			r.ResourceName += fmt.Sprintf("_%.6x", sha256.Sum256([]byte(strings.ToLower(r.InstanceState.ID))))
			r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
		}
	}
}

// completeObjects restores empty attributes that conversion dropped. AzureRM
// declares some blocks as attributes, and Terraform then requires each object
// to set every field.
func completeObjects(value any, defaults map[string]any) {
	objects, _ := value.([]any)
	for _, object := range objects {
		if fields, ok := object.(map[string]any); ok {
			for key, empty := range defaults {
				if fields[key] == nil {
					fields[key] = empty
				}
			}
		}
	}
}

func (az *AzureService) InitialCleanup() {
	az.separateNames()
	az.Service.InitialCleanup()
}

func logManagedGroup(id string) {
	log.Printf("Skipping %s: another Azure resource manages its resource group; use -R to import from it", id[strings.Index(id, "/resourceGroups/")+1:])
}
