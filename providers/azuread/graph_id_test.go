// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/manicminer/hamilton/msgraph"
)

func TestAzureADGraphMigration(t *testing.T) {
	p := AzureADProvider{}
	for _, tc := range []struct{ kind, current, legacy string }{
		{"user", "/users/example", "private-id"},
		{"application", "/applications/example", "private-id"},
		{"group", "/groups/example", "private-id"},
		{"service_principal", "/servicePrincipals/example", "private-id"},
		{"app_role_assignment", "/servicePrincipals/example/appRoleAssignedTo/role", "private-id/appRoleAssignment/role"},
	} {
		for _, id := range []string{tc.current, tc.legacy} {
			r := terraformutils.NewSimpleResource(id, "example", "azuread_"+tc.kind, "azuread", nil)
			for _, err := range []error{
				p.ValidateImportPlan(map[string][]terraformutils.Resource{"other": {r}}),
				p.ValidateFilters([]string{"azuread_" + tc.kind + "=" + id}, nil),
				p.ValidateFilters([]string{"Name=id;Value=" + id}, nil),
			} {
				if id == tc.current && err != nil {
					t.Errorf("%s current Graph path rejected: %v", tc.kind, err)
				}
				if id == tc.legacy && (err == nil || strings.Contains(err.Error(), "private-id") || !strings.Contains(err.Error(), "regenerate")) {
					t.Errorf("%s expected redacted migration guidance: %v", tc.kind, err)
				}
			}
		}
	}
}

func TestAzureADInvalidFilterTypes(t *testing.T) {
	for _, tc := range []struct{ filter, want string }{
		{"azuread_=/groups/private-id", "requires a resource type"},
		{"Type=azuread_;Name=display_name;Value=private-id", "requires a resource type"},
		{"azuread_group_member=/groups/private-id", "unsupported AzureAD filter service"},
		{"group_member=private-id", "unsupported AzureAD filter service"},
		{"group=private-id", "Microsoft Graph paths"},
	} {
		err := (AzureADProvider{}).ValidateFilters([]string{tc.filter}, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-id") {
			t.Errorf("expected redacted %q guidance, got %v", tc.want, err)
		}
	}
}

func TestAzureADAssignmentScope(t *testing.T) {
	g := &AppRoleAssignmentServiceGenerator{}
	g.ProviderName = "azuread"
	if err := g.ParseFilters([]string{"Type=azuread_app_role_assignment;Name=id;Value=/servicePrincipals/target/appRoleAssignedTo/one"}); err != nil {
		t.Fatal(err)
	}
	if !g.assignmentParentSelected("target") || g.assignmentParentSelected("grantee") || g.assignmentParentSelected("tar") {
		t.Fatal("assignment filter did not restrict resource principal discovery")
	}
	for _, id := range []string{"one", "two"} {
		if err := g.appendResource(&msgraph.AppRoleAssignment{PrincipalId: stringPtr("grantee"), ResourceId: stringPtr("target"), Id: stringPtr(id)}); err != nil {
			t.Fatal(err)
		}
	}
	g.InitialCleanup()
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "/servicePrincipals/target/appRoleAssignedTo/one" {
		t.Fatal("assignment cleanup dropped the requested assignment or retained a sibling")
	}
}
