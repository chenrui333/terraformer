// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"strings"
	"testing"

	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

func TestClientMapperDiscoverySkipsLegacyScripts(t *testing.T) {
	client := &keycloak.OpenidClientWithGenericProtocolMappers{
		OpenidClient: keycloak.OpenidClient{RealmId: "tenant", ClientId: "client-uuid"},
		ProtocolMappers: []*keycloak.GenericProtocolMapper{
			{Id: "legacy", Name: "script", ProtocolMapper: "oidc-script-based-protocol-mapper"},
			{Id: "aud", Name: "audience", ProtocolMapper: "oidc-audience-mapper"},
		},
	}
	resources := (RealmGenerator{}).createOpenIDProtocolMapperResources("display-name", client)
	if len(resources) != 1 || resources[0].InstanceInfo.Type != "keycloak_openid_audience_protocol_mapper" {
		t.Fatalf("unexpected mapper resources: %v", resources)
	}
	state := resources[0].InstanceState
	if state.ID != "aud" || state.Attributes["client_id"] != "client-uuid" || state.Attributes["realm_id"] != "tenant" || state.Meta["import_id"] != "tenant/client/client-uuid/aud" {
		t.Fatalf("incorrect client mapper identity: %+v", state)
	}
}

func TestLDAPMapperImportIdentity(t *testing.T) {
	mappers := []interface{}{&keycloak.LdapRoleMapper{Id: "roles", Name: "app roles", LdapUserFederationId: "fed-uuid"}}
	resources := (RealmGenerator{}).createLdapMapperResources("tenant", "directory", &mappers)
	if len(resources) != 1 || resources[0].InstanceInfo.Type != "keycloak_ldap_role_mapper" {
		t.Fatalf("unexpected mapper resources: %v", resources)
	}
	state := resources[0].InstanceState
	if state.ID != "roles" || state.Attributes["ldap_user_federation_id"] != "fed-uuid" || state.Attributes["realm_id"] != "tenant" || state.Meta["import_id"] != "tenant/fed-uuid/roles" {
		t.Fatalf("incorrect LDAP mapper identity: %+v", state)
	}
}

func TestKeycloakRetiredMapperFilters(t *testing.T) {
	var p KeycloakProvider
	for _, filter := range []string{"openid_script_protocol_mapper=example", "Type=keycloak_openid_script_protocol_mapper;Name=name;Value=example"} {
		err := p.ValidateFilters([]string{filter}, []string{"realms"})
		if err == nil || !strings.Contains(err.Error(), "openid_script_protocol_mapper") || strings.Contains(err.Error(), "example") {
			t.Fatalf("expected retired mapper error without filter value, got %v", err)
		}
	}
	if err := p.ValidateFilters([]string{"openid_audience_protocol_mapper=aud"}, []string{"realms"}); err != nil {
		t.Fatal(err)
	}
}
