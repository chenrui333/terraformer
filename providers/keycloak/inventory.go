// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

// Objects that Keycloak creates with every realm. The API marks only built-in
// authentication flows, so match the fixed names of the rest.
var (
	builtinClients = []string{"account", "account-console", "admin-cli", "broker", "realm-management", "security-admin-console"}
	builtinScopes  = []string{
		"acr", "address", "basic", "email", "microprofile-jwt", "offline_access", "organization",
		"phone", "profile", "role_list", "roles", "service_account", "web-origins",
	}
	builtinRoles = []string{"offline_access", "uma_authorization"}
)

func builtinClient(realm, clientID string) bool {
	// The master realm also holds one management client for each realm.
	return slices.Contains(builtinClients, clientID) || (realm == "master" && strings.HasSuffix(clientID, "-realm"))
}

func builtinRealmRole(realm, name string) bool {
	return slices.Contains(builtinRoles, name) || name == "default-roles-"+strings.ToLower(realm) ||
		(realm == "master" && (name == "admin" || name == "create-realm"))
}

// withoutBuiltins drops realm furniture unless a filter names its exact ID.
func withoutBuiltins[T any](g *RealmGenerator, realm, typ string, objects []T, id func(T) string, builtin func(T) bool) []T {
	before := len(objects)
	objects = slices.DeleteFunc(objects, func(object T) bool { return builtin(object) && !g.selectedID(typ, id(object)) })
	if skipped := before - len(objects); skipped != 0 {
		log.Printf("keycloak: skipped %d built-in %s objects in realm %s; select an exact ID to import one", skipped, typ, realm)
	}
	return objects
}

func (g *RealmGenerator) selectedID(typ, id string) bool {
	for _, filter := range g.Filter {
		filter.ServiceName = strings.TrimPrefix(filter.ServiceName, "keycloak_")
		if filter.FieldPath == "id" && filter.IsApplicable(typ) && slices.Contains(filter.AcceptableValues, id) {
			return true
		}
	}
	return false
}

const userPage = 100

// listUsers pages explicitly: without max, Keycloak silently stops after 100
// users. The client library has no paging arguments, so end its path early.
func listUsers(ctx context.Context, kck *keycloak.KeycloakClient, realm string) ([]*keycloak.User, error) {
	var users []*keycloak.User
	for {
		page, err := kck.GetUsers(ctx, fmt.Sprintf("%s/users?first=%d&max=%d&path=", realm, len(users), userPage))
		if err != nil {
			return nil, err
		}
		if len(page) != 0 && len(users) != 0 && page[0].Id == users[len(users)-userPage].Id {
			return nil, errors.New("repeated page of users")
		}
		for _, user := range page {
			user.RealmId = realm
		}
		users = append(users, page...)
		if len(page) < userPage {
			return users, nil
		}
	}
}

// listGroups returns whole trees. Since version 23 Keycloak includes subgroups
// only for a search, and an empty search matches every group.
func listGroups(ctx context.Context, kck *keycloak.KeycloakClient, realm string) ([]*keycloak.Group, error) {
	top, err := kck.GetGroups(ctx, realm)
	if err != nil || len(top) == 0 {
		return nil, err
	}
	groups, err := kck.ListGroupsWithName(ctx, realm, "")
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		group.RealmId = realm
	}
	for _, group := range top {
		if !slices.ContainsFunc(groups, func(found *keycloak.Group) bool { return found.Id == group.Id }) {
			groups = append(groups, group)
		}
	}
	return groups, nil
}

// serviceAccountRoles reads the grants of each service account. Listing the
// users of every role instead stops at 100 users and hides denied requests.
func (g RealmGenerator) serviceAccountRoles(ctx context.Context, kck *keycloak.KeycloakClient, realm string, accounts, clientNames map[string]string) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	for userID, client := range accounts {
		mappings, err := kck.GetUserRoleMappings(ctx, realm, userID)
		if err != nil {
			return nil, err
		}
		for _, mapping := range mappings.ClientMappings {
			for _, role := range mapping.Mappings {
				resources = append(resources, terraformutils.NewResource(
					userID+"/"+role.Id,
					"openid_client_service_account_role_"+normalizeResourceName(realm)+"_"+normalizeResourceName(client)+"_"+normalizeResourceName(clientNames[mapping.Id])+"_"+normalizeResourceName(role.Name),
					"keycloak_openid_client_service_account_role",
					"keycloak",
					map[string]string{
						"realm_id":                realm,
						"service_account_user_id": userID,
						"client_id":               mapping.Id,
						"role":                    role.Name,
					},
					[]string{},
					map[string]interface{}{},
				))
			}
		}
	}
	return resources, nil
}

// setReference links to a selected object. Otherwise it keeps the literal
// value, for example when a filter or the built-in rule left the object out.
func setReference(item map[string]interface{}, field string, references map[string]string, key string) {
	if ref := references[key]; ref != "" {
		item[field] = ref
	}
}

func references(values []interface{}, known map[string]string, prefix string) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = value.(string)
		if ref := known[prefix+result[i]]; ref != "" {
			result[i] = ref
		}
	}
	slices.Sort(result)
	return result
}

// removeClientSecret keeps the credential out of configuration and state. The
// argument is optional and computed, so omitting it does not rotate the secret.
func removeClientSecret(r *terraformutils.Resource) error {
	delete(r.Item, "client_secret")
	state := r.InstanceState
	delete(state.Attributes, "client_secret")
	if len(state.TypedAttributes) == 0 {
		return nil
	}
	var attrs map[string]json.RawMessage
	if err := json.Unmarshal(state.TypedAttributes, &attrs); err != nil {
		return errors.New("keycloak: invalid client state")
	}
	attrs["client_secret"] = json.RawMessage("null")
	raw, err := json.Marshal(attrs)
	if err != nil {
		return errors.New("keycloak: invalid client state")
	}
	state.SetTypedAttributes(raw)
	return nil
}
