// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources/v4"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type RoleAssignmentGenerator struct {
	AzureService
}

const roleAssignmentPath = "/providers/Microsoft.Authorization/roleAssignments/"

type roleAssignmentProperties struct {
	Scope string
}

func (g *RoleAssignmentGenerator) InitResources() error {
	api, err := g.inventory("Microsoft.Authorization/roleAssignments", "2022-04-01")
	if err != nil {
		return err
	}
	path := api.collection(api.group)
	owned := strings.TrimSuffix(path, "/providers/"+api.provider)
	if ids := g.exactIDs("role_assignment"); ids != nil {
		return g.loadExact(api, owned, ids)
	}
	managed, err := g.managedGroups()
	if err != nil {
		return err
	}
	first, err := url.Parse(api.endpoint(path))
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	for next := first.String(); next != ""; {
		u, err := url.Parse(next)
		if err != nil || u.Scheme != first.Scheme || !strings.EqualFold(u.Host, first.Host) || u.User != nil ||
			!samePath(u, first) || u.Query().Get("api-version") != api.version || seen[next] {
			return errors.New("invalid or repeated role assignment continuation")
		}
		seen[next] = true
		var page struct {
			Value    []armItem[roleAssignmentProperties]
			NextLink string
		}
		if err := api.get(next, &page); err != nil {
			return err
		}
		if page.Value == nil {
			return errors.New("missing role assignment inventory")
		}
		for _, item := range page.Value {
			if err := g.appendAssignment(item, owned, managed, false); err != nil {
				return err
			}
		}
		next = page.NextLink
	}
	return nil
}

func (g *RoleAssignmentGenerator) appendAssignment(item armItem[roleAssignmentProperties], owned string, managed map[string]bool, explicit bool) error {
	scope := item.Properties.Scope
	if !armSegment(item.Name) || !strings.EqualFold(item.ID, strings.TrimSuffix(scope, "/")+roleAssignmentPath+item.Name) {
		return errors.New("unexpected role assignment scope")
	}
	id := canonicalScope(scope) + roleAssignmentPath + item.Name
	// Lists include grants inherited from management groups and, for a
	// resource group, from its subscription.
	if !withinScope(scope, owned) {
		return g.ineligibleARM(importreport.ReasonOwnership, "role_assignment", id, "it is granted outside the selected subscription or resource group", explicit)
	}
	skip, err := inManagedGroup(managed, scopeGroup(scope))
	if err != nil {
		return err
	}
	if skip {
		return g.ineligibleARM(importreport.ReasonProviderManaged, "role_assignment", id, "another Azure resource manages its resource group; select the group with -R", explicit)
	}
	g.matchState("role_assignment", id)
	g.appendARM("role_assignment", id, item.Name)
	return nil
}

// loadExact reads each selected assignment and its own resource group. It
// needs no permission to list either.
func (g *RoleAssignmentGenerator) loadExact(api *armInventory, owned string, ids []string) error {
	for _, id := range ids {
		scope, name, ok := cutFold(id, roleAssignmentPath)
		if !ok || !armSegment(name) || strings.ContainsAny(id, `\?#%`) || slices.Contains(strings.Split(id, "/"), "..") {
			return errors.New("role_assignment requires a full ARM role assignment ID")
		}
		if !withinScope(scope, owned) {
			return g.ineligibleARM(importreport.ReasonOwnership, "role_assignment", id, "it is granted outside the selected subscription or resource group", true)
		}
		var item armItem[roleAssignmentProperties]
		if err := api.get(api.endpoint(id), &item); err != nil {
			return err
		}
		if !strings.EqualFold(item.ID, id) {
			return errors.New("unexpected role assignment identity")
		}
		var managed map[string]bool // Not checked with -R.
		if group := scopeGroup(scope); group != "" && api.group == "" {
			subscription, _, credential, options := g.getClientArgs()
			client, err := armresources.NewResourceGroupsClient(subscription, credential, options)
			if err != nil {
				return err
			}
			owner, err := client.Get(context.Background(), group, nil)
			if err != nil {
				return err
			}
			managed = map[string]bool{strings.ToLower(group): managedByAzure(owner.ManagedBy)}
		}
		if err := g.appendAssignment(item, owned, managed, true); err != nil {
			return err
		}
	}
	return nil
}

// exactIDs returns the IDs that every ID filter accepts, or nil if no typed
// filter names one.
func (az *AzureService) exactIDs(kind string) []string {
	var ids []string
	typed := false
	for _, f := range az.Filter {
		if f.FieldPath != "id" || !f.IsApplicable(kind) {
			continue
		}
		typed = typed || f.ServiceName == kind
		if ids == nil {
			ids = append([]string{}, f.AcceptableValues...)
			continue
		}
		ids = slices.DeleteFunc(ids, func(id string) bool {
			return !slices.ContainsFunc(f.AcceptableValues, func(value string) bool { return strings.EqualFold(value, id) })
		})
	}
	if !typed {
		return nil
	}
	slices.SortFunc(ids, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return slices.CompactFunc(ids, strings.EqualFold)
}

func withinScope(scope, owned string) bool {
	return strings.EqualFold(scope, owned) || (len(scope) > len(owned) && strings.EqualFold(scope[:len(owned)+1], owned+"/"))
}

func scopeGroup(scope string) string {
	if parts := strings.Split(scope, "/"); len(parts) > 4 && strings.EqualFold(parts[3], "resourceGroups") {
		return parts[4]
	}
	return ""
}

func cutFold(s, separator string) (before, after string, ok bool) {
	i := strings.LastIndex(strings.ToLower(s), strings.ToLower(separator))
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(separator):], true
}

// matchState rewrites a filter for this ID in any casing to the ID in state,
// because filters compare the two exactly.
func (az *AzureService) matchState(kind, id string) {
	for _, f := range az.Filter {
		if f.FieldPath != "id" || !f.IsApplicable(kind) {
			continue
		}
		for i, value := range f.AcceptableValues {
			if strings.EqualFold(value, id) {
				f.AcceptableValues[i] = id
			}
		}
	}
}

// AzureRM looks up these two keys in the ID by exact case.
func canonicalScope(scope string) string {
	parts := strings.Split(scope, "/")
	if len(parts) > 2 && strings.EqualFold(parts[1], "subscriptions") {
		parts[1] = "subscriptions"
	}
	if len(parts) > 4 && strings.EqualFold(parts[3], "resourceGroups") {
		parts[3] = "resourceGroups"
	}
	return strings.Join(parts, "/")
}

// AzureRM reads both forms of the role but accepts one. The ID also covers
// custom roles, whose names can change.
func (g *RoleAssignmentGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.Item["role_definition_id"] != nil {
			delete(r.Item, "role_definition_name")
		}
		switch r.Item["principal_type"] {
		case "User", "Group", "ServicePrincipal":
		default:
			delete(r.Item, "principal_type")
		}
	}
	return nil
}
