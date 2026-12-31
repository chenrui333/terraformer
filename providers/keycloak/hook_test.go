// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestHookAcceptsMissingArguments(t *testing.T) {
	g := &RealmGenerator{}
	for _, kind := range []string{"keycloak_group", "keycloak_openid_client", "keycloak_role", "keycloak_user", "keycloak_group_memberships", "keycloak_ldap_role_mapper",
		"keycloak_authentication_execution", "keycloak_openid_client_service_account_role"} {
		r := terraformutils.NewSimpleResource(kind, kind, kind, "keycloak", nil)
		r.Item = map[string]any{"name": "costs $5"}
		g.Resources = append(g.Resources, r)
	}
	g.Resources[0].InstanceState.Attributes["name"] = "costs $5"
	realm := terraformutils.NewSimpleResource("realm", "realm", "keycloak_realm", "keycloak", nil)
	realm.InstanceState.Attributes["ssl_required"] = "all"
	realm.Item = map[string]any{"internationalization": []any{map[string]any{"supported_locales": []any{"fr", "en"}}, map[string]any{}}}
	g.Resources = append(g.Resources, realm)
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if got := g.Resources[0].Item["name"]; got != "costs $5" {
		t.Errorf("a dollar sign alone needs no escape: %v", got)
	}
	want := []any{map[string]any{"supported_locales": []any{"en", "fr"}}, map[string]any{}}
	if got := realm.Item["internationalization"]; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRealmWithoutSSLPolicyIsLeftOut(t *testing.T) {
	g := &RealmGenerator{}
	skips := &importreport.Skips{}
	g.CollectSkips(skips)
	for id, policy := range map[string]string{"unknown": "", "strict": "all"} {
		r := terraformutils.NewSimpleResource(id, id, "keycloak_realm", "keycloak", nil)
		r.InstanceState.Attributes["ssl_required"] = policy
		g.Resources = append(g.Resources, r)
	}
	user := terraformutils.NewSimpleResource("user", "user", "keycloak_user", "keycloak", nil)
	user.Item = map[string]any{"realm_id": "unknown", "username": "ada"}
	g.Resources = append(g.Resources, user)
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "strict" || user.Item["realm_id"] != "unknown" {
		t.Errorf("got %v", g.Resources)
	}
	if got := skips.All(); len(got) != 1 || got[0].Reason != importreport.ReasonUnsupported || got[0].Objects != 1 {
		t.Errorf("counted %v", got)
	}
}

func TestUnsetEvictionTimeIsLeftOut(t *testing.T) {
	r := terraformutils.NewSimpleResource("ldap", "ldap", "keycloak_ldap_user_federation", "keycloak", nil)
	r.Item = map[string]any{"cache": []any{map[string]any{"policy": "EVICT_DAILY", "eviction_day": "-1", "eviction_hour": "0", "eviction_minute": "30"}}}
	g := &RealmGenerator{}
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"cache": []any{map[string]any{"policy": "EVICT_DAILY", "eviction_hour": "0", "eviction_minute": "30"}}}
	if got := g.Resources[0].Item; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
