// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

// Objects that Keycloak creates with every realm. The API marks only built-in
// authentication flows, so match the fixed names of the rest.
var (
	builtinClients = []string{"account", "account-console", "admin-cli", "broker", "realm-management", "security-admin-console"}
	builtinScopes  = []string{
		"acr", "address", "email", "microprofile-jwt", "offline_access",
		"phone", "profile", "role_list", "roles", "web-origins",
	}
	// Only some versions create these, with a fixed description. See
	// OIDCLoginProtocolFactory in Keycloak.
	versionedScopes = map[string]string{
		"basic":           "OpenID Connect scope for add all basic claims to the token",
		"organization":    "Additional claims about the organization a subject belongs to",
		"service_account": "Specific scope for a client enabled for service accounts",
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

// builtinScope returns why a scope is left out. If a version-dependent one has
// another description, a user can have created or changed it.
func builtinScope(scope *keycloak.OpenidClientScope) importreport.Reason {
	description, versioned := versionedScopes[scope.Name]
	if versioned && scope.Description != description {
		return importreport.ReasonOperatorInput
	}
	return providerManaged(versioned || slices.Contains(builtinScopes, scope.Name))
}

func providerManaged(builtin bool) importreport.Reason {
	if builtin {
		return importreport.ReasonProviderManaged
	}
	return ""
}

// withoutBuiltins drops objects that have a reason to be left out, unless a
// filter names their exact ID.
func withoutBuiltins[T any](g *RealmGenerator, realm, typ string, objects []T, id func(T) string, builtin func(T) importreport.Reason) []T {
	before := len(objects)
	objects = slices.DeleteFunc(objects, func(object T) bool {
		reason := builtin(object)
		skip := reason != "" && !g.selectedID(typ, id(object))
		if skip {
			g.CountSkipped(reason, "keycloak_"+typ, id(object))
			if reason == importreport.ReasonOperatorInput {
				log.Printf("keycloak: %s %s in realm %s has a built-in name, but can be yours", typ, id(object), realm)
			}
		}
		return skip
	})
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

// The mapper types that the client library returns. It drops all others.
var ldapMapperTypes = []string{
	"full-name-ldap-mapper", "group-ldap-mapper", "hardcoded-ldap-attribute-mapper", "hardcoded-ldap-group-mapper",
	"hardcoded-ldap-role-mapper", "msad-lds-user-account-control-mapper", "msad-user-account-control-mapper",
	"role-ldap-mapper", "user-attribute-ldap-mapper",
}

// countUnknownLDAPMappers reports the mappers that the client library drops.
// Only its list of federations returns every component with its type. End the
// path of that request early, so that it lists the mappers of one federation.
func (g *RealmGenerator) countUnknownLDAPMappers(ctx context.Context, kck *keycloak.KeycloakClient, realm, federation string) {
	const kind = "keycloak_ldap_custom_mapper"
	components, err := kck.GetCustomUserFederations(ctx, realm+"/components?parent="+federation+"&type=org.keycloak.storage.ldap.mappers.LDAPStorageMapper#", "")
	if err != nil {
		log.Printf("keycloak: could not check for LDAP mappers of other types in realm %s", realm)
		g.CountUnread(importreport.ReasonFor(err, importreport.ReasonIncompleteDiscovery), kind)
		return
	}
	for _, mapper := range *components {
		if !slices.Contains(ldapMapperTypes, mapper.ProviderId) {
			log.Printf("keycloak: skipped an LDAP mapper of type %q in realm %s; its settings can hold a secret", mapper.ProviderId, realm)
			g.CountSkipped(importreport.ReasonUnsupported, kind, mapper.Id)
		}
	}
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
