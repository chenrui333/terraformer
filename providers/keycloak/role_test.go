// SPDX-License-Identifier: Apache-2.0

package keycloak

import (
	"slices"
	"testing"

	"github.com/keycloak/terraform-provider-keycloak/keycloak"
)

func TestFilteredClientRoleReferences(t *testing.T) {
	var g RealmGenerator
	g.Resources = g.createRoleResources([]*keycloak.Role{
		{RealmId: "tenant", Id: "reviewer-id", Name: "reviewer"},
		{RealmId: "tenant", Id: "reader-id", Name: "reader"},
	})
	role := &g.Resources[0]
	if role.InstanceState.ID != "reviewer-id" || role.InstanceState.Meta["import_id"] != "tenant/reviewer-id" {
		t.Fatalf("incorrect role identity: %+v", role.InstanceState)
	}
	role.Item = map[string]interface{}{
		"realm_id": "tenant", "realm_internal_id": "tenant-uuid", "client_id": "external-client", "name": "reviewer",
		"composite_roles": []interface{}{"external-role", "reader-id"},
	}
	g.Resources[1].Item = map[string]interface{}{"realm_id": "tenant", "name": "reader"}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	want := []string{"${keycloak_role." + g.Resources[1].ResourceName + ".id}", "external-role"}
	if role.Item["realm_id"] != "tenant" || role.Item["realm_internal_id"] != nil || role.Item["client_id"] != "external-client" ||
		!slices.Equal(role.Item["composite_roles"].([]string), want) {
		t.Fatalf("expected only the managed member to become a reference: %v", role.Item)
	}
}
