// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"reflect"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

func (g RealmGenerator) createRealmResources(realms []*keycloak.Realm) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, realm := range realms {
		resources = append(resources, terraformutils.NewSimpleResource(
			realm.Realm,
			"realm_"+normalizeResourceName(realm.Realm),
			"keycloak_realm",
			"keycloak",
			[]string{},
		))
	}
	return resources
}

func (g RealmGenerator) createRequiredActionResources(requiredActions []*keycloak.RequiredAction) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, requiredAction := range requiredActions {
		resources = append(resources, terraformutils.NewResource(
			requiredAction.RealmId+"/"+requiredAction.Alias,
			"required_action_"+normalizeResourceName(requiredAction.RealmId)+"_"+normalizeResourceName(requiredAction.Alias),
			"keycloak_required_action",
			"keycloak",
			map[string]string{
				"realm_id": requiredAction.RealmId,
				"alias":    requiredAction.Alias,
			},
			[]string{},
			map[string]interface{}{},
		))
	}
	return resources
}

func (g RealmGenerator) createCustomUserFederationResources(customUserFederations *[]keycloak.CustomUserFederation) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, customUserFederation := range *customUserFederations {
		if customUserFederation.ProviderId == "ldap" {
			if customUserFederation.Config["bindCredential"][0] != "" {
				var bindDn string
				for _, i := range strings.Split(customUserFederation.Config["bindDn"][0], ",") {
					attrib := strings.Split(i, "=")
					if strings.ToLower(attrib[0]) == "cn" {
						bindDn = attrib[1]
					}
				}
				resources = append(resources, terraformutils.NewResource(
					customUserFederation.Id,
					"ldap_user_federation_"+normalizeResourceName(customUserFederation.RealmId)+"_"+normalizeResourceName(customUserFederation.Name)+"_"+normalizeResourceName(bindDn),
					"keycloak_ldap_user_federation",
					"keycloak",
					map[string]string{
						"realm_id":    customUserFederation.RealmId,
						"provider_id": customUserFederation.ProviderId,
						"bind_dn":     bindDn,
					},
					[]string{},
					map[string]interface{}{},
				))
			} else {
				resources = append(resources, terraformutils.NewResource(
					customUserFederation.Id,
					"ldap_user_federation_"+normalizeResourceName(customUserFederation.RealmId)+"_"+normalizeResourceName(customUserFederation.Name),
					"keycloak_ldap_user_federation",
					"keycloak",
					map[string]string{
						"realm_id":    customUserFederation.RealmId,
						"provider_id": customUserFederation.ProviderId,
					},
					[]string{},
					map[string]interface{}{},
				))
			}
		}
	}
	return resources
}

func (g RealmGenerator) createLdapMapperResources(realmID, providerName string, mappers *[]interface{}) []terraformutils.Resource {
	var resources []terraformutils.Resource
	var providerID string
	var mapperID string
	var mapperName string
	var mapperType string
	var name string
	mapperNames := make(map[string]int)
	for _, mapper := range *mappers {
		switch reflect.TypeOf(mapper).String() {
		case "*keycloak.LdapFullNameMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapFullNameMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapFullNameMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapFullNameMapper).Name
			mapperType = "full_name"
		case "*keycloak.LdapGroupMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapGroupMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapGroupMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapGroupMapper).Name
			mapperType = "group"
		case "*keycloak.LdapRoleMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapRoleMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapRoleMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapRoleMapper).Name
			mapperType = "role"
		case "*keycloak.LdapHardcodedGroupMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedGroupMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedGroupMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedGroupMapper).Name
			mapperType = "hardcoded_group"
		case "*keycloak.LdapHardcodedRoleMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedRoleMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedRoleMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedRoleMapper).Name
			mapperType = "hardcoded_role"
		case "*keycloak.LdapMsadLdsUserAccountControlMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapMsadLdsUserAccountControlMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapMsadLdsUserAccountControlMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapMsadLdsUserAccountControlMapper).Name
			mapperType = "msad_lds_user_account_control"
		case "*keycloak.LdapMsadUserAccountControlMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapMsadUserAccountControlMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapMsadUserAccountControlMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapMsadUserAccountControlMapper).Name
			mapperType = "msad_user_account_control"
		case "*keycloak.LdapUserAttributeMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapUserAttributeMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapUserAttributeMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapUserAttributeMapper).Name
			mapperType = "user_attribute"
		case "*keycloak.LdapHardcodedAttributeMapper":
			providerID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedAttributeMapper).LdapUserFederationId
			mapperID = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedAttributeMapper).Id
			mapperName = reflect.ValueOf(mapper).Interface().(*keycloak.LdapHardcodedAttributeMapper).Name
			mapperType = "hardcoded_attribute"
		default:
			g.CountUnread(importreport.ReasonUnsupported, "keycloak_ldap_custom_mapper")
			continue
		}
		name = "ldap_" + mapperType + "_mapper_" + normalizeResourceName(realmID) + "_" + normalizeResourceName(providerName) + "_" + normalizeResourceName(mapperName)
		for k, v := range mapperNames {
			if k == name {
				v++
				name += strconv.Itoa(v)
			}
		}
		if name == "ldap_"+mapperType+"_mapper_"+normalizeResourceName(realmID)+"_"+normalizeResourceName(providerName)+"_"+normalizeResourceName(mapperName) {
			mapperNames[name] = 1
		}
		resource := terraformutils.NewResource(
			mapperID,
			name,
			"keycloak_ldap_"+mapperType+"_mapper",
			"keycloak",
			map[string]string{
				"realm_id":                realmID,
				"ldap_user_federation_id": providerID,
			},
			[]string{},
			map[string]interface{}{},
		)
		resource.InstanceState.Meta = map[string]interface{}{"import_id": realmID + "/" + providerID + "/" + mapperID}
		resources = append(resources, resource)
	}
	return resources
}
