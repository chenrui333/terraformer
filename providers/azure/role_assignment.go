// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"errors"
	"net/url"
	"strings"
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
	managed, err := g.managedGroups()
	if err != nil {
		return err
	}
	path := api.collection(api.group)
	owned := strings.TrimSuffix(path, "/providers/"+api.provider)
	first, err := url.Parse(api.endpoint(path))
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	for next := first.String(); next != ""; {
		u, err := url.Parse(next)
		if err != nil || u.Scheme != first.Scheme || !strings.EqualFold(u.Host, first.Host) || u.User != nil ||
			!strings.EqualFold(u.Path, first.Path) || u.Query().Get("api-version") != api.version || seen[next] {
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
			scope := item.Properties.Scope
			if !armSegment(item.Name) || !strings.EqualFold(item.ID, strings.TrimSuffix(scope, "/")+roleAssignmentPath+item.Name) {
				return errors.New("unexpected role assignment scope")
			}
			id := canonicalScope(scope) + roleAssignmentPath + item.Name
			// The list includes grants inherited from management groups and,
			// for a resource group, from its subscription.
			reason := ""
			if !strings.EqualFold(scope, owned) && (len(scope) <= len(owned) || !strings.EqualFold(scope[:len(owned)+1], owned+"/")) {
				reason = "it is inherited from outside the selected subscription or resource group"
			} else if parts := strings.Split(scope, "/"); len(parts) > 4 && managed[strings.ToLower(parts[4])] {
				reason = "another Azure resource manages its resource group; select the group with -R"
			}
			explicit := g.selectsFold("role_assignment", id)
			if reason != "" {
				if err := ineligibleARM(id, reason, explicit); err != nil {
					return err
				}
				continue
			}
			g.appendARM("role_assignment", id, item.Name)
		}
		next = page.NextLink
	}
	return nil
}

// selectsFold reports whether a typed filter names this ID in any casing, and
// rewrites the filter to match the ID in state.
func (az *AzureService) selectsFold(kind, id string) bool {
	selected := false
	for _, f := range az.Filter {
		if f.FieldPath != "id" || f.ServiceName != kind {
			continue
		}
		for i, value := range f.AcceptableValues {
			if strings.EqualFold(value, id) {
				f.AcceptableValues[i] = id
				selected = true
			}
		}
	}
	return selected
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
