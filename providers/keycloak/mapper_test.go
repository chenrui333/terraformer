// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

func TestClientMapperDiscoverySkipsLegacyScripts(t *testing.T) {
	client := &keycloak.OpenidClientWithGenericProtocolMappers{
		OpenidClient: keycloak.OpenidClient{RealmId: "tenant", ClientId: "client-uuid"},
		ProtocolMappers: []*keycloak.GenericProtocolMapper{
			{Id: "legacy", Name: "script", ProtocolMapper: "oidc-script-based-protocol-mapper"},
			{Id: "claim", Name: "address", ProtocolMapper: "oidc-address-mapper"},
			{Id: "aud", Name: "audience", ProtocolMapper: "oidc-audience-mapper"},
		},
	}
	var skips importreport.Skips
	var g RealmGenerator
	g.CollectSkips(&skips)
	resources := g.createOpenIDProtocolMapperResources("display-name", client)
	if want := []importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: "keycloak_generic_protocol_mapper", Objects: 2}}; !slices.Equal(skips.All(), want) {
		t.Fatalf("got skips %v, want %v", skips.All(), want)
	}
	if len(resources) != 1 || resources[0].InstanceInfo.Type != "keycloak_openid_audience_protocol_mapper" {
		t.Fatalf("unexpected mapper resources: %v", resources)
	}
	state := resources[0].InstanceState
	if state.ID != "aud" || state.Attributes["client_id"] != "client-uuid" || state.Attributes["realm_id"] != "tenant" || state.Meta["import_id"] != "tenant/client/client-uuid/aud" {
		t.Fatalf("incorrect client mapper identity: %+v", state)
	}
}

func TestClientMappersReferenceTheirClient(t *testing.T) {
	var g RealmGenerator
	g.Resources = g.createOpenIDClientResources([]*keycloak.OpenidClient{{Id: "client-uuid", RealmId: "tenant", ClientId: "app"}})
	g.Resources = append(g.Resources, g.createOpenIDProtocolMapperResources("app", &keycloak.OpenidClientWithGenericProtocolMappers{
		OpenidClient: keycloak.OpenidClient{RealmId: "tenant", ClientId: "client-uuid"},
		ProtocolMappers: []*keycloak.GenericProtocolMapper{
			{Id: "aud", Name: "audience", ProtocolMapper: "oidc-audience-mapper"},
			{Id: "sub", Name: "subject", ProtocolMapper: "oidc-sub-mapper"},
		},
	})...)
	if len(g.Resources) != 3 || g.Resources[2].InstanceInfo.Type != "keycloak_openid_sub_protocol_mapper" ||
		g.Resources[2].InstanceState.Meta["import_id"] != "tenant/client/client-uuid/sub" {
		t.Fatalf("unexpected mapper resources: %v", g.Resources)
	}
	g.Resources[0].Item = map[string]interface{}{"realm_id": "tenant", "client_id": "app"}
	for i := range g.Resources[1:] {
		g.Resources[i+1].Item = map[string]interface{}{"realm_id": "tenant", "client_id": "client-uuid"}
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	want := "${keycloak_openid_client." + g.Resources[0].ResourceName + ".id}"
	for _, r := range g.Resources[1:] {
		if got := r.Item["client_id"]; got != want {
			t.Errorf("%s: client_id = %v, want %s", r.InstanceInfo.Type, got, want)
		}
	}
}

func TestLDAPMapperImportIdentity(t *testing.T) {
	mappers := []interface{}{
		&keycloak.LdapRoleMapper{Id: "roles", Name: "app roles", LdapUserFederationId: "fed-uuid"},
		&keycloak.LdapHardcodedAttributeMapper{Id: "team", Name: "team", LdapUserFederationId: "fed-uuid"},
	}
	resources := (RealmGenerator{}).createLdapMapperResources("tenant", "directory", &mappers)
	if len(resources) != 2 || resources[0].InstanceInfo.Type != "keycloak_ldap_role_mapper" || resources[1].InstanceInfo.Type != "keycloak_ldap_hardcoded_attribute_mapper" {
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
