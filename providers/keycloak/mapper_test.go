// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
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

// The client library drops mapper types that it does not know.
func TestUnknownLDAPMappersAreCounted(t *testing.T) {
	const kind = "keycloak_ldap_custom_mapper"
	for _, tc := range []struct {
		name, reply, filter string
		want                []importreport.Skip
	}{
		{"known", `[{"id":"a","name":"a","providerId":"group-ldap-mapper"}]`, "", nil},
		{"unknown", `[{"id":"a","providerId":"group-ldap-mapper"},{"id":"b","providerId":"kerberos-principal-attribute-mapper"},{"id":"c","providerId":"certificate-ldap-mapper"}]`, "",
			[]importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: kind, Objects: 2}}},
		{"requested", `[{"id":"b","providerId":"certificate-ldap-mapper"},{"id":"c","providerId":"certificate-ldap-mapper"}]`, "b",
			[]importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: kind, Objects: 1, Requested: true}}},
		{"unreadable", `[{"id":"b","providerId":"custom","config":{"priority":["high"]}}]`, "",
			[]importreport.Skip{{Reason: importreport.ReasonIncompleteDiscovery, Type: kind, Lists: 1}}},
	} {
		client := testKeycloak(t, func(w http.ResponseWriter, r *http.Request) {
			query := r.URL.Query()
			if r.URL.Path != "/admin/realms/tenant/components" || len(query) != 2 || query.Get("parent") != "fed-uuid" ||
				query.Get("type") != "org.keycloak.storage.ldap.mappers.LDAPStorageMapper" {
				t.Errorf("unexpected request %s", r.URL)
			}
			fmt.Fprint(w, tc.reply)
		})
		var skips importreport.Skips
		var g RealmGenerator
		g.ProviderName = "keycloak"
		g.CollectSkips(&skips)
		if tc.filter != "" {
			g.Filter = []terraformutils.ResourceFilter{{ServiceName: "ldap_custom_mapper", FieldPath: "id", AcceptableValues: []string{tc.filter}}}
		}
		g.countUnknownLDAPMappers(t.Context(), client, "tenant", "fed-uuid")
		if got := skips.All(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: counted %v, want %v", tc.name, got, tc.want)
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
