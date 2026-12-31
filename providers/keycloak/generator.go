// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	terraformerVersion "github.com/chenrui333/terraformer/version"
	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

type RealmGenerator struct {
	KeycloakService
}

func (g *RealmGenerator) InitResources() error {
	var realms []*keycloak.Realm
	var realmsGroups []*keycloak.Group
	ctx := context.TODO()

	// Connect to keycloak instance
	userAgent := fmt.Sprintf("Terraformer/%s (+https://github.com/chenrui333/terraformer)", terraformerVersion.Version)
	kck, err := keycloak.NewKeycloakClient(
		ctx,
		g.GetArgs()["url"].(string),
		g.GetArgs()["base_path"].(string),
		"",
		g.GetArgs()["client_id"].(string),
		g.GetArgs()["client_secret"].(string),
		g.GetArgs()["realm"].(string),
		"",
		"",
		"",
		"",
		"",
		"",
		"",
		true,
		g.GetArgs()["client_timeout"].(int),
		g.GetArgs()["root_ca_certificate"].(string),
		g.GetArgs()["tls_insecure_skip_verify"].(bool),
		"",
		"",
		userAgent,
		g.GetArgs()["red_hat_sso"].(bool),
		make(map[string]string),
		"", // keycloakVersion
	)
	if err != nil {
		return errors.New("keycloak: could not connect to Keycloak")
	}

	// Get realm resources
	target := g.GetArgs()["target"].(string)
	if target == "" {
		realms, err = kck.GetRealms(ctx)
		if err != nil {
			return errors.New("keycloak: could not get realms attributes in Keycloak")
		}
	} else {
		realm, err := kck.GetRealm(ctx, target)
		if err != nil {
			return errors.New("keycloak: could not get " + target + " realm attributes in Keycloak")
		}
		realms = append(realms, realm)
	}
	g.Resources = append(g.Resources, g.createRealmResources(realms)...)

	// For each realm, get resources
	for _, realm := range realms {
		// Get required actions resources
		requiredActions, err := kck.GetRequiredActions(ctx, realm.Realm)
		if err != nil {
			return fmt.Errorf("keycloak: could not get required actions of realm %s in Keycloak. err: %w", realm.Realm, err)
		}
		g.Resources = append(g.Resources, g.createRequiredActionResources(requiredActions)...)

		// Get top-level authentication flows resources
		authenticationFlows, err := kck.ListAuthenticationFlows(ctx, realm.Realm)
		if err != nil {
			return fmt.Errorf("keycloak: could not get authentication flows of realm %s in Keycloak. err: %w", realm.Realm, err)
		}
		authenticationFlows = withoutBuiltins(g, realm.Realm, "authentication_flow", authenticationFlows,
			func(flow *keycloak.AuthenticationFlow) string { return flow.Id },
			func(flow *keycloak.AuthenticationFlow) importreport.Reason { return providerManaged(flow.BuiltIn) })
		g.Resources = append(g.Resources, g.createAuthenticationFlowResources(authenticationFlows)...)

		// For each authentication flow, get subFlow, execution and execution config resources
		for _, topLevelAuthenticationFlow := range authenticationFlows {
			authenticationSubFlowOrExecutions, err := kck.ListAuthenticationExecutions(ctx, realm.Realm, topLevelAuthenticationFlow.Alias)
			if err != nil {
				return fmt.Errorf("keycloak: could not get authentication executions of authentication flow %s of realm %s in Keycloak. err: %w",
					topLevelAuthenticationFlow.Alias, realm.Realm, err)
			}

			var stack []*keycloak.AuthenticationExecutionInfo
			parentFlowAlias := topLevelAuthenticationFlow.Alias

			for _, authenticationSubFlowOrExecution := range authenticationSubFlowOrExecutions {
				// Find the parent flow alias
				if len(stack) > 0 {
					previous := stack[len(stack)-1]
					if authenticationSubFlowOrExecution.Level < previous.Level {
						// Find the last sub flow/execution for the current level
						stack = stack[:authenticationSubFlowOrExecution.Level+1]
						previous = stack[len(stack)-1]
					}
					if authenticationSubFlowOrExecution.Level == previous.Level {
						// Same level sub flow/execution, it means that the sub flow/execution has same parent flow of the last sub flow/execution
						parentFlowAlias = previous.ParentFlowAlias
					} else if authenticationSubFlowOrExecution.Level > previous.Level {
						// Deep level sub flow/execution, it means that the parent flow is the last sub flow/execution
						if previous.AuthenticationFlow {
							parentFlowAlias = previous.Alias
						} else {
							return errors.New("keycloak: invalid parent sub flow, it should be a sub flow but it's an execution")
						}
					}
				}

				var resource terraformutils.Resource

				switch authenticationSubFlowOrExecution.AuthenticationFlow {
				case true:
					authenticationSubFlow, err := kck.GetAuthenticationSubFlow(ctx, realm.Realm, parentFlowAlias, authenticationSubFlowOrExecution.FlowId)
					if err != nil {
						return fmt.Errorf("keycloak: could not get authentication subflow %s of realm %s in Keycloak. err: %w",
							authenticationSubFlowOrExecution.FlowId, realm.Realm, err)
					}

					// Need to store the alias and parent flow alias
					authenticationSubFlowOrExecution.Alias = authenticationSubFlow.Alias
					authenticationSubFlowOrExecution.ParentFlowAlias = parentFlowAlias

					resource = g.createAuthenticationSubFlowResource(authenticationSubFlow)
					g.Resources = append(g.Resources, resource)

				case false:
					authenticationExecution, err := kck.GetAuthenticationExecution(ctx, realm.Realm, parentFlowAlias, authenticationSubFlowOrExecution.Id)
					if err != nil {
						return fmt.Errorf("keycloak: could not get authentication execution %s of realm %s in Keycloak. err: %w",
							authenticationSubFlowOrExecution.Id, realm.Realm, err)
					}

					// Need to store the parent flow alias
					authenticationSubFlowOrExecution.ParentFlowAlias = parentFlowAlias

					resource = g.createAuthenticationExecutionResource(authenticationExecution)
					g.Resources = append(g.Resources, resource)

					if authenticationSubFlowOrExecution.AuthenticationConfig != "" {
						authenticationExecutionConfig := &keycloak.AuthenticationExecutionConfig{
							RealmId:     realm.Realm,
							Id:          authenticationSubFlowOrExecution.AuthenticationConfig,
							ExecutionId: authenticationSubFlowOrExecution.Id,
						}
						err := kck.GetAuthenticationExecutionConfig(ctx, authenticationExecutionConfig)
						if err != nil {
							return fmt.Errorf("keycloak: could not get authentication execution config %s of realm %s in Keycloak. err: %w",
								authenticationExecutionConfig.Id, realm.Realm, err)
						}

						g.Resources = append(g.Resources, g.createAuthenticationExecutionConfigResource(authenticationExecutionConfig))
					}
				}

				if len(stack) > 0 && authenticationSubFlowOrExecution.Index > 0 {
					previous := stack[len(stack)-1]
					var resourceType string
					var resourceName string
					if previous.AuthenticationFlow {
						resourceType = "keycloak_authentication_subflow"
						resourceName = "authentication_subflow_" +
							normalizeResourceName(realm.Realm) + "_" + normalizeResourceName(previous.FlowId)
					} else {
						resourceType = "keycloak_authentication_execution"
						resourceName = "authentication_execution_" +
							normalizeResourceName(realm.Realm) + "_" + normalizeResourceName(previous.Id)
					}
					resource.AdditionalFields["depends_on"] = []string{resourceType + "." + terraformutils.TfSanitize(resourceName)}
				}

				// Stack the current sub flow/execution
				if len(stack) > 0 && stack[len(stack)-1].Level == authenticationSubFlowOrExecution.Level {
					// Replace it if it's same level
					stack[len(stack)-1] = authenticationSubFlowOrExecution
				} else {
					stack = append(stack, authenticationSubFlowOrExecution)
				}
			}
		}

		// Get custom federations resources
		// TODO: support kerberos user federation
		customUserFederations, err := kck.GetCustomUserFederations(ctx, realm.Realm, realm.Id)
		if err != nil {
			return errors.New("keycloak: could not get custom user federations of realm " + realm.Id + " in Keycloak")
		}
		g.Resources = append(g.Resources, g.createCustomUserFederationResources(customUserFederations)...)

		// For each custom federation, get mappers resources
		for _, customUserFederation := range *customUserFederations {
			if customUserFederation.ProviderId == "ldap" {
				mappers, err := kck.GetLdapUserFederationMappers(ctx, realm.Realm, customUserFederation.Id)
				if err != nil {
					return errors.New("keycloak: could not get mappers of ldap user federation " + customUserFederation.Name + " of realm " + realm.Realm + " in Keycloak")
				}
				g.Resources = append(g.Resources, g.createLdapMapperResources(realm.Realm, customUserFederation.Name, mappers)...)
				g.countUnknownLDAPMappers(ctx, kck, realm.Realm, customUserFederation.Id)
			}
		}

		// Get groups tree and default groups resources
		realmGroups, err := listGroups(ctx, kck, realm.Realm)
		if err != nil {
			return errors.New("keycloak: could not get groups of realm " + realm.Realm + " in Keycloak")
		}
		realmsGroups = append(realmsGroups, realmGroups...)
		defaultGroups, err := kck.GetDefaultGroups(ctx, realm.Realm)
		if err != nil {
			return errors.New("keycloak: could not get default groups of realm " + realm.Realm + " in Keycloak")
		}
		if len(defaultGroups) > 0 {
			g.Resources = append(g.Resources, g.createDefaultGroupResource(realm.Realm))
		}

		// Get users resources
		realmUsers, err := listUsers(ctx, kck, realm.Realm)
		if err != nil {
			return errors.New("keycloak: could not get users of realm " + realm.Realm + " in Keycloak")
		}
		g.Resources = append(g.Resources, g.createUserResources(realmUsers)...)

		// Get realm open id client scopes resources
		realmScopes, err := kck.ListOpenidClientScopesWithFilter(ctx, realm.Realm, func(_ *keycloak.OpenidClientScope) bool { return true })
		if err != nil {
			return errors.New("keycloak: could not get realm scopes of realm " + realm.Realm + " in Keycloak")
		}
		realmScopes = withoutBuiltins(g, realm.Realm, "openid_client_scope", realmScopes,
			func(scope *keycloak.OpenidClientScope) string { return scope.Id },
			builtinScope)
		g.Resources = append(g.Resources, g.createScopeResources(realm.Realm, realmScopes)...)

		// Get open id clients
		realmClients, err := kck.GetOpenidClients(ctx, realm.Realm, false)
		if err != nil {
			return errors.New("keycloak: could not get open id clients of realm " + realm.Realm + " in Keycloak")
		}
		mapClientIDs := map[string]string{}
		for _, client := range realmClients {
			mapClientIDs[client.Id] = client.ClientId
		}
		realmClients = withoutBuiltins(g, realm.Realm, "openid_client", realmClients,
			func(client *keycloak.OpenidClient) string { return client.Id },
			func(client *keycloak.OpenidClient) importreport.Reason {
				return providerManaged(builtinClient(realm.Realm, client.ClientId))
			})
		g.Resources = append(g.Resources, g.createOpenIDClientResources(realmClients)...)

		// For each open id client, get resources
		serviceAccounts := map[string]string{}
		mapContainerIDs := map[string]string{}
		for _, client := range realmClients {
			mapContainerIDs[client.Id] = "_" + client.ClientId

			// Get open id client protocol mappers resources
			clientMappers, err := kck.GetGenericProtocolMappers(ctx, realm.Realm, client.Id)
			if err != nil {
				return errors.New("keycloak: could not get protocol mappers of open id client " + client.ClientId + " of realm " + realm.Realm + " in Keycloak")
			}
			g.Resources = append(g.Resources, g.createOpenIDProtocolMapperResources(client.ClientId, clientMappers)...)

			// Get open id client default scopes resources
			clientScopes, err := kck.GetOpenidDefaultClientScopes(ctx, realm.Realm, client.Id)
			if err != nil {
				return errors.New("keycloak: could not get default client scopes of open id client " + client.ClientId + " of realm " + realm.Realm + " in Keycloak")
			}
			if len(*clientScopes) > 0 {
				g.Resources = append(g.Resources, g.createOpenidClientScopesResources(realm.Realm, client.Id, client.ClientId, "default", clientScopes))
			}

			// Get open id client optional scopes resources
			clientScopes, err = kck.GetOpenidOptionalClientScopes(ctx, realm.Realm, client.Id)
			if err != nil {
				return errors.New("keycloak: could not get optional client scopes of open id client " + client.ClientId + " of realm " + realm.Realm + " in Keycloak")
			}
			if len(*clientScopes) > 0 {
				g.Resources = append(g.Resources, g.createOpenidClientScopesResources(realm.Realm, client.Id, client.ClientId, "optional", clientScopes))
			}

			// Prepare a slice to be able to link roles associated to service account roles to be associated to the open id client, only if service accounts are enabled
			if !client.ServiceAccountsEnabled {
				continue
			}
			serviceAccountUser, err := kck.GetOpenidClientServiceAccountUserId(ctx, realm.Realm, client.Id)
			if err != nil {
				return errors.New("keycloak: could not get service account user associated to open id client " + client.ClientId + " of realm " + realm.Realm + " in Keycloak")
			}
			serviceAccounts[serviceAccountUser.Id] = client.ClientId
		}

		// Get open id client roles
		clientRoles, err := kck.GetClientRoles(ctx, realm.Realm, realmClients)
		if err != nil {
			return errors.New("keycloak: could not get open id clients roles of realm " + realm.Realm + " in Keycloak")
		}

		// Get roles
		realmRoles, err := kck.GetRealmRoles(ctx, realm.Realm)
		if err != nil {
			return errors.New("keycloak: could not get realm roles of realm " + realm.Realm + " in Keycloak")
		}

		realmRoles = withoutBuiltins(g, realm.Realm, "role", realmRoles,
			func(role *keycloak.Role) string { return role.Id },
			func(role *keycloak.Role) importreport.Reason {
				return providerManaged(builtinRealmRole(realm.Realm, role.Name))
			})

		// Set ContainerId of the roles, for realm = "", for open id clients = "_" + client.ClientId
		// and get roles resources
		mapContainerIDs[realm.Realm] = ""
		roles := append([]*keycloak.Role{}, clientRoles...)
		roles = append(roles, realmRoles...)
		for _, role := range roles {
			role.ContainerId = mapContainerIDs[role.ContainerId]
		}
		g.Resources = append(g.Resources, g.createRoleResources(roles)...)

		// Get service account roles resources
		serviceAccountRoles, err := g.serviceAccountRoles(ctx, kck, realm.Realm, serviceAccounts, mapClientIDs)
		if err != nil {
			return errors.New("keycloak: could not get service account roles of realm " + realm.Realm + " in Keycloak")
		}
		g.Resources = append(g.Resources, serviceAccountRoles...)
	}

	// Parse the groups trees, and get all the groups
	// Get groups resources
	groups := g.flattenGroups(realmsGroups, "")
	names := groupNames(groups)
	g.Resources = append(g.Resources, g.createGroupResources(groups, names)...)

	// For each group, get group memberships and roles resources
	for _, group := range groups {
		// Get group members resources
		members, err := kck.GetGroupMembers(ctx, group.RealmId, group.Id)
		if err != nil {
			return errors.New("keycloak: could not get group members of group " + group.Name + " in Keycloak")
		}
		if len(members) > 0 {
			groupMembers := make([]string, len(members))
			for k, member := range members {
				groupMembers[k] = member.Username
			}
			g.Resources = append(g.Resources, g.createGroupMembershipsResource(group.RealmId, group.Id, names[group.Id], groupMembers))
		}

		// Get group roles resources
		// For realm roles and open id clients roles
		groupDetails, err := kck.GetGroup(ctx, group.RealmId, group.Id)
		if err != nil {
			return errors.New("keycloak: could not get details about group " + group.Name + " in Keycloak")
		}
		hasRoles := len(groupDetails.RealmRoles) > 0
		for _, clientRoles := range groupDetails.ClientRoles {
			hasRoles = hasRoles || len(clientRoles) > 0
		}
		if hasRoles {
			g.Resources = append(g.Resources, g.createGroupRolesResource(group.RealmId, group.Id, names[group.Id]))
		}
	}

	return nil
}

func (g *RealmGenerator) PostConvertHook() error {
	// The provider reads -1 for a cache without a fixed time, but refuses it.
	g.OmitValue("keycloak_ldap_user_federation", "-1", "cache.eviction_day", "cache.eviction_hour", "cache.eviction_minute")
	// Without an SSL policy, the provider would set its default, which can be weaker,
	// and it refuses each update with an empty one.
	g.Resources = slices.DeleteFunc(g.Resources, func(r terraformutils.Resource) bool {
		if r.InstanceInfo.Type != "keycloak_realm" || r.InstanceState.Attributes["ssl_required"] != "" {
			return false
		}
		g.CountSkipped(importreport.ReasonUnsupported, "keycloak_realm", r.InstanceState.ID)
		return true
	})
	mapRealmIDs := map[string]string{}
	mapUserFederationIDs := map[string]string{}
	mapGroupIDs := map[string]string{}
	mapClientIDs := map[string]string{}
	mapClientNames := map[string]string{}
	mapClientClientIDs := map[string]string{}
	mapClientClientNames := map[string]string{}
	mapServiceAccountUserIDs := map[string]string{}
	mapRoleIDs := map[string]string{}
	mapClientRoleNames := map[string]string{}
	mapClientRoleShortNames := map[string]string{}
	mapScopeNames := map[string]string{}
	mapUserNames := map[string]string{}
	mapGroupNames := map[string]string{}
	mapAuthenticationFlowAliases := map[string]string{}
	mapAuthenticationExecutionIDs := map[string]string{}

	// Set slices to be able to map IDs with Terraform variables
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "keycloak_realm" &&
			r.InstanceInfo.Type != "keycloak_ldap_user_federation" &&
			r.InstanceInfo.Type != "keycloak_group" &&
			r.InstanceInfo.Type != "keycloak_openid_client" &&
			r.InstanceInfo.Type != "keycloak_role" &&
			r.InstanceInfo.Type != "keycloak_openid_client_scope" &&
			r.InstanceInfo.Type != "keycloak_user" &&
			r.InstanceInfo.Type != "keycloak_authentication_flow" &&
			r.InstanceInfo.Type != "keycloak_authentication_subflow" &&
			r.InstanceInfo.Type != "keycloak_authentication_execution" {
			continue
		}
		if r.InstanceInfo.Type == "keycloak_realm" {
			mapRealmIDs[r.InstanceState.ID] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".id}"
		}
		if r.InstanceInfo.Type == "keycloak_ldap_user_federation" {
			mapUserFederationIDs[text(r.Item["realm_id"])+"_"+r.InstanceState.ID] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".id}"
		}
		if r.InstanceInfo.Type == "keycloak_group" {
			mapGroupIDs[text(r.Item["realm_id"])+"_"+r.InstanceState.ID] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".id}"
			mapGroupNames[text(r.Item["realm_id"])+"_"+text(r.Item["name"])] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".name}"
		}
		if r.InstanceInfo.Type == "keycloak_openid_client" {
			mapClientIDs[text(r.Item["realm_id"])+"_"+r.InstanceState.ID] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".id}"
			mapClientNames[text(r.Item["realm_id"])+"_"+r.InstanceState.ID] = text(r.Item["client_id"])
			mapClientClientNames[text(r.Item["realm_id"])+"_"+r.InstanceState.ID] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".client_id}"
			mapClientClientIDs[text(r.Item["realm_id"])+"_"+r.InstanceState.Attributes["client_id"]] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".client_id}"
			if _, exist := r.InstanceState.Attributes["service_account_user_id"]; exist {
				mapServiceAccountUserIDs[text(r.Item["realm_id"])+"_"+r.InstanceState.Attributes["service_account_user_id"]] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".service_account_user_id}"
			}
		}
		if r.InstanceInfo.Type == "keycloak_openid_client_scope" {
			mapScopeNames[text(r.Item["realm_id"])+"_"+text(r.Item["name"])] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".name}"
		}
		if r.InstanceInfo.Type == "keycloak_user" {
			mapUserNames[text(r.Item["realm_id"])+"_"+text(r.Item["username"])] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".username}"
		}
		if r.InstanceInfo.Type == "keycloak_authentication_flow" || r.InstanceInfo.Type == "keycloak_authentication_subflow" {
			mapAuthenticationFlowAliases[text(r.Item["realm_id"])+"_"+text(r.Item["alias"])] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".alias}"
		}
		if r.InstanceInfo.Type == "keycloak_authentication_execution" {
			mapAuthenticationExecutionIDs[text(r.Item["realm_id"])+"_"+r.InstanceState.ID] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".id}"
		}
	}

	// Set slices to be able to map IDs with Terraform variables
	// Separate loop for roles to avoid fetching with a key that is not present in the map
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "keycloak_role" {
			mapRoleIDs[text(r.Item["realm_id"])+"_"+r.InstanceState.ID] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".id}"
			if _, exist := r.Item["client_id"]; exist {
				mapClientRoleNames[text(r.Item["realm_id"])+"_"+mapClientNames[text(r.Item["realm_id"])+"_"+text(r.Item["client_id"])]+"."+text(r.Item["name"])] = mapClientClientNames[text(r.Item["realm_id"])+"_"+text(r.Item["client_id"])] + ".${" + r.InstanceInfo.Type + "." + r.ResourceName + ".name}"
				mapClientRoleShortNames[text(r.Item["realm_id"])+"_"+mapClientNames[text(r.Item["realm_id"])+"_"+text(r.Item["client_id"])]+"."+text(r.Item["name"])] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".name}"
			} else {
				mapClientRoleNames[text(r.Item["realm_id"])+"_"+text(r.Item["name"])] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".name}"
			}
		}
	}

	// For each resource, modify import if needed...
	for i, r := range g.Resources {
		// Sort supported_locales to get reproducible results for keycloak_realm resources
		if r.InstanceInfo.Type == "keycloak_realm" {
			if _, exist := r.Item["internationalization"]; exist {
				for _, v := range items(r.Item["internationalization"]) {
					block, _ := v.(map[string]interface{})
					if locales := items(block["supported_locales"]); locales != nil {
						sort.Slice(locales, func(a, b int) bool { return text(locales[a]) < text(locales[b]) })
					}
				}
			}
		}

		// Sort group_ids to get reproducible results for keycloak_default_groups resources
		// Set an empty string slice if the attribute doesn't exist as it is mandatory
		if r.InstanceInfo.Type == "keycloak_default_groups" {
			if groupIDs, ok := r.Item["group_ids"].([]interface{}); ok {
				r.Item["group_ids"] = references(groupIDs, mapGroupIDs, text(r.Item["realm_id"])+"_")
			} else {
				g.Resources[i].Item["group_ids"] = []string{}
			}
		}

		// Sort valid_redirect_uris and web_origins to get reproducible results for keycloak_openid_client resources
		if r.InstanceInfo.Type == "keycloak_openid_client" {
			if _, exist := r.Item["valid_redirect_uris"]; exist {
				sortedValidRedirectUris := make([]string, len(items(r.Item["valid_redirect_uris"])))
				for k, v := range items(r.Item["valid_redirect_uris"]) {
					sortedValidRedirectUris[k] = v.(string)
				}
				sort.Strings(sortedValidRedirectUris)
				g.Resources[i].Item["valid_redirect_uris"] = sortedValidRedirectUris
			}

			if _, exist := r.Item["web_origins"]; exist {
				sortedWebOrigins := make([]string, len(items(r.Item["web_origins"])))
				for k, v := range items(r.Item["web_origins"]) {
					sortedWebOrigins[k] = v.(string)
				}
				sort.Strings(sortedWebOrigins)
				g.Resources[i].Item["web_origins"] = sortedWebOrigins
			}
		}

		// Sort composite_roles to get reproducible results for keycloak_role resources
		if _, exist := r.Item["composite_roles"]; exist && r.InstanceInfo.Type == "keycloak_role" {
			r.Item["composite_roles"] = references(items(r.Item["composite_roles"]), mapRoleIDs, text(r.Item["realm_id"])+"_")
		}

		// Sort default_scopes to get reproducible results for keycloak_openid_client_default_scopes resources
		if _, exist := r.Item["default_scopes"]; exist && r.InstanceInfo.Type == "keycloak_openid_client_default_scopes" {
			r.Item["default_scopes"] = references(items(r.Item["default_scopes"]), mapScopeNames, text(r.Item["realm_id"])+"_")
		}

		// Sort optional_scopes to get reproducible results for keycloak_openid_client_optional_scopes resources
		if _, exist := r.Item["optional_scopes"]; exist && r.InstanceInfo.Type == "keycloak_openid_client_optional_scopes" {
			r.Item["optional_scopes"] = references(items(r.Item["optional_scopes"]), mapScopeNames, text(r.Item["realm_id"])+"_")
		}

		// Sort role_ids to get reproducible results for keycloak_group_roles resources
		if r.InstanceInfo.Type == "keycloak_group_roles" {
			if roleIDs, ok := r.Item["role_ids"].([]interface{}); ok {
				r.Item["role_ids"] = references(roleIDs, mapRoleIDs, text(r.Item["realm_id"])+"_")
			} else {
				g.Resources[i].Item["role_ids"] = []string{}
			}
		}

		// Sort members to get reproducible results for keycloak_group_memberships resources
		// Map members to keycloak_user.foo.username Terraform variables
		if r.InstanceInfo.Type == "keycloak_group_memberships" {
			r.Item["members"] = references(items(r.Item["members"]), mapUserNames, text(r.Item["realm_id"])+"_")
		}

		// Map ldap_user_federation_id attributes to keycloak_ldap_user_federation.foo.id Terraform variables for ldap mappers resources
		if r.InstanceInfo.Type == "keycloak_ldap_full_name_mapper" ||
			r.InstanceInfo.Type == "keycloak_ldap_group_mapper" ||
			r.InstanceInfo.Type == "keycloak_ldap_role_mapper" ||
			r.InstanceInfo.Type == "keycloak_ldap_hardcoded_attribute_mapper" ||
			r.InstanceInfo.Type == "keycloak_ldap_hardcoded_group_mapper" ||
			r.InstanceInfo.Type == "keycloak_ldap_hardcoded_role_mapper" ||
			r.InstanceInfo.Type == "keycloak_ldap_msad_lds_user_account_control_mapper" ||
			r.InstanceInfo.Type == "keycloak_ldap_msad_user_account_control_mapper" ||
			r.InstanceInfo.Type == "keycloak_ldap_user_attribute_mapper" {
			setReference(r.Item, "ldap_user_federation_id", mapUserFederationIDs, text(r.Item["realm_id"])+"_"+text(g.Resources[i].Item["ldap_user_federation_id"]))
		}

		// Map group to keycloak_group.foo.name Terraform variables for ldap hardcoded group mapper resources
		if r.InstanceInfo.Type == "keycloak_ldap_hardcoded_group_mapper" {
			setReference(r.Item, "group", mapGroupNames, text(r.Item["realm_id"])+"_"+text(r.Item["group"]))
		}

		// Map role to Terraform variables for ldap hardcoded role mapper resources
		if r.InstanceInfo.Type == "keycloak_ldap_hardcoded_role_mapper" {
			setReference(r.Item, "role", mapClientRoleNames, text(r.Item["realm_id"])+"_"+text(r.Item["role"]))
		}

		// Map parent_id to keycloak_group.foo.id Terraform variables for keycloak_group resources
		if _, exist := r.Item["parent_id"]; exist && r.InstanceInfo.Type == "keycloak_group" {
			setReference(r.Item, "parent_id", mapGroupIDs, text(r.Item["realm_id"])+"_"+text(r.Item["parent_id"]))
		}

		// Map group_id to keycloak_group.foo.id Terraform variables for keycloak_group_memberships and keycloak_group_roles resources
		if r.InstanceInfo.Type == "keycloak_group_memberships" || r.InstanceInfo.Type == "keycloak_group_roles" {
			setReference(r.Item, "group_id", mapGroupIDs, text(r.Item["realm_id"])+"_"+text(r.Item["group_id"]))
		}

		// Map service_account_user_id to keycloak_openid_client.foo.service_account_user_id Terraform variables for service account role resources
		if r.InstanceInfo.Type == "keycloak_openid_client_service_account_role" {
			setReference(r.Item, "service_account_user_id", mapServiceAccountUserIDs, text(r.Item["realm_id"])+"_"+text(r.Item["service_account_user_id"]))
			setReference(r.Item, "role", mapClientRoleShortNames, text(r.Item["realm_id"])+"_"+mapClientNames[text(r.Item["realm_id"])+"_"+text(r.Item["client_id"])]+"."+text(r.Item["role"]))
		}

		// Map client_id attributes to keycloak_openid_client.foo.id Terraform variables for open id mappers resources
		if _, exist := r.Item["client_id"]; exist && (r.InstanceInfo.Type == "keycloak_openid_client_service_account_role" ||
			r.InstanceInfo.Type == "keycloak_openid_audience_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_audience_resolve_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_full_name_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_group_membership_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_hardcoded_claim_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_hardcoded_role_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_sub_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_user_attribute_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_user_client_role_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_user_property_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_user_realm_role_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_user_session_note_protocol_mapper" ||
			r.InstanceInfo.Type == "keycloak_openid_client_default_scopes" ||
			r.InstanceInfo.Type == "keycloak_openid_client_optional_scopes" ||
			r.InstanceInfo.Type == "keycloak_role") {
			if ref, ok := mapClientIDs[text(r.Item["realm_id"])+"_"+text(r.Item["client_id"])]; ok {
				g.Resources[i].Item["client_id"] = ref
			}
		}

		// Map included_client_audience to keycloak_openid_client.foo.client_id Terraform variables for open id audience mapper resources
		if _, exist := r.Item["included_client_audience"]; exist && r.InstanceInfo.Type == "keycloak_openid_audience_protocol_mapper" {
			setReference(r.Item, "included_client_audience", mapClientClientIDs, text(r.Item["realm_id"])+"_"+text(r.Item["included_client_audience"]))
		}

		// Map parent_flow_alias attributes to keycloak_authentication_(sub)flow.foo.alias Terraform variables for authentication subflow and execution resources
		if r.InstanceInfo.Type == "keycloak_authentication_subflow" || r.InstanceInfo.Type == "keycloak_authentication_execution" {
			setReference(r.Item, "parent_flow_alias", mapAuthenticationFlowAliases, text(r.Item["realm_id"])+"_"+text(r.Item["parent_flow_alias"]))
		}

		// Map execution_id attributes to keycloak_authentication_execution_config.foo.execution_id Terraform variables for authentication execution config resources
		if r.InstanceInfo.Type == "keycloak_authentication_execution_config" {
			setReference(r.Item, "execution_id", mapAuthenticationExecutionIDs, text(r.Item["realm_id"])+"_"+text(r.Item["execution_id"]))
		}

		// Keycloak refresh can return both selectors, but configuration accepts only one.
		// Keep the name-based selector and references in HCL, and both IDs in state.
		if r.Item["realm_id"] != nil || r.Item["realm"] != nil {
			delete(r.Item, "realm_internal_id")
		}

		// Map realm_id attributes to keycloak_realm.foo.id Terraform variables for all the resources (almost all resources have this attribute)
		if realmID, ok := r.Item["realm_id"].(string); ok {
			if ref, found := mapRealmIDs[realmID]; found {
				g.Resources[i].Item["realm_id"] = ref
			}
		}
	}
	return nil
}

// A refreshed object can lack any argument.
func text(value any) string {
	s, _ := value.(string)
	return s
}

func items(value any) []any {
	list, _ := value.([]any)
	return list
}
