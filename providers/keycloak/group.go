// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

// groupNames returns the address of each group by ID. Groups under different
// parents can share a name, so those also carry their ID.
func groupNames(groups []*keycloak.Group) map[string]string {
	key := func(group *keycloak.Group) string {
		return normalizeResourceName(group.RealmId) + "_" + normalizeResourceName(group.Name)
	}
	count := make(map[string]int, len(groups))
	for _, group := range groups {
		count[key(group)]++
	}
	names := make(map[string]string, len(groups))
	for _, group := range groups {
		name := key(group)
		if count[name] > 1 {
			name += "_" + group.Id
		}
		names[group.Id] = name
	}
	return names
}

func (g RealmGenerator) createGroupResources(groups []*keycloak.Group, names map[string]string) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, group := range groups {
		resources = append(resources, terraformutils.NewResource(
			group.Id,
			"group_"+names[group.Id],
			"keycloak_group",
			"keycloak",
			map[string]string{
				"realm_id": group.RealmId,
			},
			[]string{},
			map[string]interface{}{},
		))
	}
	return resources
}

func (g RealmGenerator) createDefaultGroupResource(realmID string) terraformutils.Resource {
	return terraformutils.NewResource(
		realmID+"/default-groups",
		"default_groups_"+normalizeResourceName(realmID),
		"keycloak_default_groups",
		"keycloak",
		map[string]string{
			"realm_id": realmID,
		},
		[]string{},
		map[string]interface{}{},
	)
}

func (g RealmGenerator) createGroupMembershipsResource(realmID, groupID, name string, members []string) terraformutils.Resource {
	return terraformutils.NewResource(
		realmID+"/group-memberships/"+groupID,
		"group_memberships_"+name,
		"keycloak_group_memberships",
		"keycloak",
		map[string]string{
			"realm_id": realmID,
			"group_id": groupID,
			"members":  strings.Join(members, ","),
		},
		[]string{},
		map[string]interface{}{},
	)
}

func (g RealmGenerator) createGroupRolesResource(realmID, groupID, name string) terraformutils.Resource {
	return terraformutils.NewResource(
		realmID+"/"+groupID,
		"group_roles_"+name,
		"keycloak_group_roles",
		"keycloak",
		map[string]string{
			"realm_id": realmID,
			"group_id": groupID,
			// Without this the provider reads only roles already in state.
			"exhaustive": "true",
		},
		[]string{},
		map[string]interface{}{},
	)
}

func (g *RealmGenerator) flattenGroups(groups []*keycloak.Group, realmID string) []*keycloak.Group {
	var flattenedGroups []*keycloak.Group
	for _, group := range groups {
		if realmID != "" {
			group.RealmId = realmID
		}
		flattenedGroups = append(flattenedGroups, group)
		if len(group.SubGroups) > 0 {
			subGroups := g.flattenGroups(group.SubGroups, group.RealmId)
			flattenedGroups = append(flattenedGroups, subGroups...)
		}
	}
	return flattenedGroups
}
