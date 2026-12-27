// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

func testKeycloak(t *testing.T, handler func(http.ResponseWriter, *http.Request)) *keycloak.KeycloakClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/protocol/openid-connect/token") {
			fmt.Fprint(w, `{"access_token":"fixture","token_type":"Bearer","expires_in":3600}`)
			return
		}
		if r.URL.Path == "/admin/serverinfo" {
			fmt.Fprint(w, `{"systemInfo":{"version":"26.4.0"}}`)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := keycloak.NewKeycloakClient(t.Context(), server.URL, "", "", "inventory", "fixture", "master",
		"", "", "", "", "", "", "", true, 5, "", false, "", "", "test", false, map[string]string{}, "")
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestListUsersReadsEveryPage(t *testing.T) {
	repeat := false
	client := testKeycloak(t, func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		first, err := strconv.Atoi(query.Get("first"))
		if r.URL.Path != "/admin/realms/tenant/users" || query.Get("max") != "100" || err != nil {
			t.Errorf("unexpected request %s", r.URL)
		}
		if repeat {
			first = 0
		}
		users := []map[string]any{}
		for i := first; i < min(first+100, 130); i++ {
			users = append(users, map[string]any{"id": strconv.Itoa(i), "username": "user" + strconv.Itoa(i)})
		}
		if err := json.NewEncoder(w).Encode(users); err != nil {
			t.Error(err)
		}
	})
	users, err := listUsers(t.Context(), client, "tenant")
	if err != nil || len(users) != 130 || users[129].Id != "129" || users[129].RealmId != "tenant" {
		t.Fatalf("read %d users: %v", len(users), err)
	}
	repeat = true
	if _, err := listUsers(t.Context(), client, "tenant"); err == nil {
		t.Fatal("accepted a repeated page")
	}
}

func TestListGroupsIncludesSubgroups(t *testing.T) {
	client := testKeycloak(t, func(w http.ResponseWriter, r *http.Request) {
		if !r.URL.Query().Has("search") {
			fmt.Fprint(w, `[{"id":"a","name":"a"},{"id":"b","name":"b"}]`)
			return
		}
		fmt.Fprint(w, `[{"id":"a","name":"a","subGroups":[{"id":"a1","name":"a1","subGroups":[{"id":"a2","name":"a2"}]}]}]`)
	})
	trees, err := listGroups(t.Context(), client, "tenant")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, group := range (&RealmGenerator{}).flattenGroups(trees, "") {
		if group.RealmId != "tenant" {
			t.Errorf("group %s has realm %q", group.Id, group.RealmId)
		}
		ids = append(ids, group.Id)
	}
	if !slices.Equal(ids, []string{"a", "a1", "a2", "b"}) {
		t.Fatalf("groups = %v", ids)
	}
}

func TestServiceAccountRolesReportDenial(t *testing.T) {
	client := testKeycloak(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/realms/tenant/users/denied/role-mappings" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `{"clientMappings":{"api":{"id":"api-uuid","client":"api","mappings":[{"id":"role-uuid","name":"reader"}]}}}`)
	})
	rows, err := (RealmGenerator{}).serviceAccountRoles(t.Context(), client, "tenant", map[string]string{"user": "worker"}, map[string]string{"api-uuid": "api"})
	if err != nil || len(rows) != 1 || rows[0].InstanceState.ID != "user/role-uuid" || rows[0].InstanceState.Attributes["client_id"] != "api-uuid" {
		t.Fatalf("grants = %v, %v", rows, err)
	}
	if _, err := (RealmGenerator{}).serviceAccountRoles(t.Context(), client, "tenant", map[string]string{"denied": "worker"}, nil); err == nil {
		t.Fatal("ignored a denied role mapping")
	}
}

func TestBuiltinObjectsNeedExactSelection(t *testing.T) {
	clients := func() []*keycloak.OpenidClient {
		return []*keycloak.OpenidClient{{Id: "1", ClientId: "account"}, {Id: "2", ClientId: "orders"}, {Id: "3", ClientId: "orders-realm"}}
	}
	for _, tc := range []struct {
		realm, filter string
		want          int
	}{{"tenant", "", 2}, {"master", "", 1}, {"tenant", "openid_client=1", 3}, {"tenant", "keycloak_openid_client=1", 3}, {"tenant", "role=1", 2}} {
		g := &RealmGenerator{}
		if tc.filter != "" {
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
		}
		got := withoutBuiltins(g, tc.realm, "openid_client", clients(),
			func(client *keycloak.OpenidClient) string { return client.Id },
			func(client *keycloak.OpenidClient) importreport.Reason {
				return providerManaged(builtinClient(tc.realm, client.ClientId))
			})
		if len(got) != tc.want {
			t.Errorf("%s %q kept %d clients, want %d", tc.realm, tc.filter, len(got), tc.want)
		}
	}
	for name, want := range map[string]bool{"default-roles-tenant": true, "offline_access": true, "admin": false, "deployer": false} {
		if builtinRealmRole("Tenant", name) != want {
			t.Errorf("%s: want built-in = %t", name, want)
		}
	}
}

// Keycloak 24 has no such scopes, so a user can have created one.
func TestScopesOfSomeVersionsNeedTheirDescription(t *testing.T) {
	scope := func(name, description string) *keycloak.OpenidClientScope {
		return &keycloak.OpenidClientScope{Id: name, Name: name, Description: description}
	}
	for _, tc := range []struct {
		name   string
		scopes []*keycloak.OpenidClientScope
		want   []importreport.Skip
	}{
		{"healthy", []*keycloak.OpenidClientScope{
			scope("profile", "changed by the user"),
			scope("basic", "OpenID Connect scope for add all basic claims to the token"),
			scope("organization", "Additional claims about the organization a subject belongs to"),
			scope("service_account", "Specific scope for a client enabled for service accounts"),
		}, []importreport.Skip{{Reason: importreport.ReasonProviderManaged, Type: "keycloak_openid_client_scope", Objects: 4}}},
		{"created by a user", []*keycloak.OpenidClientScope{scope("organization", "Our departments"), scope("basic", ""), scope("service_account", "Bots")},
			[]importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "keycloak_openid_client_scope", Objects: 3}}},
	} {
		g, skips := &RealmGenerator{}, &importreport.Skips{}
		g.CollectSkips(skips)
		kept := withoutBuiltins(g, "tenant", "openid_client_scope", append(tc.scopes, scope("orders", "")),
			func(scope *keycloak.OpenidClientScope) string { return scope.Id }, builtinScope)
		if len(kept) != 1 || kept[0].Name != "orders" {
			t.Errorf("%s: kept %v", tc.name, kept)
		}
		if got := skips.All(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: counted %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestUnselectedReferencesStayLiteral(t *testing.T) {
	row := func(typ, id string, item map[string]any) terraformutils.Resource {
		item["realm_id"] = "tenant"
		r := terraformutils.NewSimpleResource(id, id, "keycloak_"+typ, "keycloak", nil)
		r.Item = item
		return r
	}
	g := &RealmGenerator{}
	client := row("openid_client", "client", map[string]any{"client_id": "orders", "client_secret": "fixture-secret"})
	client.InstanceState.Attributes["client_secret"] = "fixture-secret"
	client.InstanceState.SetTypedAttributes([]byte(`{"id":"client","client_secret":"fixture-secret"}`))
	g.Resources = []terraformutils.Resource{
		client,
		row("group", "child", map[string]any{"name": "child", "parent_id": "parent"}),
		row("group_roles", "roles", map[string]any{"group_id": "other", "role_ids": []any{"role"}}),
		row("default_groups", "defaults", map[string]any{"group_ids": []any{"parent"}}),
		row("openid_client_default_scopes", "scopes", map[string]any{"client_id": "client", "default_scopes": []any{"profile"}}),
	}
	if err := credentialtest.Convert(g); err != nil {
		t.Fatal(err)
	}
	items := g.Resources
	if items[0].Item["client_secret"] != nil || strings.Contains(string(items[0].InstanceState.TypedAttributes), "fixture") || items[0].InstanceState.Attributes["client_secret"] != "" {
		t.Error("exported a client secret")
	}
	if items[1].Item["parent_id"] != "parent" || items[2].Item["group_id"] != "other" ||
		!slices.Equal(items[2].Item["role_ids"].([]string), []string{"role"}) ||
		!slices.Equal(items[3].Item["group_ids"].([]string), []string{"parent"}) ||
		!slices.Equal(items[4].Item["default_scopes"].([]string), []string{"profile"}) {
		t.Errorf("lost an unselected reference: %v", items)
	}
}

func TestGroupsSharingANameKeepSeparateAddresses(t *testing.T) {
	groups := []*keycloak.Group{
		{Id: "1", RealmId: "demo", Name: "platform"},
		{Id: "2", RealmId: "demo", Name: "release"},
		{Id: "3", RealmId: "demo", Name: "release"},
	}
	names := groupNames(groups)
	if names["1"] != "demo_platform" || names["2"] == names["3"] {
		t.Fatalf("group addresses = %v", names)
	}
}

func TestGroupRolesReadEveryRole(t *testing.T) {
	r := RealmGenerator{}.createGroupRolesResource("demo", "1", "demo_platform")
	if r.InstanceState.Attributes["exhaustive"] != "true" {
		t.Fatalf("the provider would drop every role: %v", r.InstanceState.Attributes)
	}
}
