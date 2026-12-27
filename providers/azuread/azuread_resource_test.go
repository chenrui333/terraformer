// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestAzureADAppendResourceFallsBackToIDName(t *testing.T) {
	tests := []struct {
		name     string
		append   func() ([]terraformutils.Resource, error)
		wantID   string
		wantName string
		wantType string
	}{
		{
			name: "application",
			append: func() ([]terraformutils.Resource, error) {
				generator := &ApplicationServiceGenerator{}
				err := generator.appendDirectoryObject("application", &directoryObject{ID: "application-id"})
				return generator.Resources, err
			},
			wantID:   "/applications/application-id",
			wantName: "application-id",
			wantType: "azuread_application",
		},
		{
			name: "group",
			append: func() ([]terraformutils.Resource, error) {
				generator := &GroupServiceGenerator{}
				err := generator.appendDirectoryObject("group", &directoryObject{ID: "group-id"})
				return generator.Resources, err
			},
			wantID:   "/groups/group-id",
			wantName: "group-id",
			wantType: "azuread_group",
		},
		{
			name: "service principal",
			append: func() ([]terraformutils.Resource, error) {
				generator := &ServicePrincipalServiceGenerator{}
				err := generator.appendDirectoryObject("service_principal", &directoryObject{ID: "principal-id"})
				return generator.Resources, err
			},
			wantID:   "/servicePrincipals/principal-id",
			wantName: "principal-id",
			wantType: "azuread_service_principal",
		},
		{
			name: "user",
			append: func() ([]terraformutils.Resource, error) {
				generator := &UserServiceGenerator{}
				err := generator.appendDirectoryObject("user", &directoryObject{ID: "user-id"})
				return generator.Resources, err
			},
			wantID:   "/users/user-id",
			wantName: "user-id",
			wantType: "azuread_user",
		},
		{
			name: "app role assignment",
			append: func() ([]terraformutils.Resource, error) {
				generator := &AppRoleAssignmentServiceGenerator{}
				err := generator.appendResource(&appRoleAssignment{
					ID:          "assignment-id",
					PrincipalID: "principal-id",
					ResourceID:  "target-id",
				})
				return generator.Resources, err
			},
			wantID:   "/servicePrincipals/target-id/appRoleAssignedTo/assignment-id",
			wantName: "/servicePrincipals/target-id/appRoleAssignedTo/assignment-id",
			wantType: "azuread_app_role_assignment",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resources, err := tt.append()
			if err != nil {
				t.Fatalf("expected no error: %v", err)
			}
			if len(resources) != 1 {
				t.Fatalf("resources len = %d, want 1", len(resources))
			}
			resource := resources[0]
			if value, ok := resource.InstanceState.Attributes["writeback_enabled"]; ok != (tt.wantType == "azuread_group") || (ok && value != "false") {
				t.Fatalf("unexpected writeback seed for %s: %q", tt.wantType, value)
			}
			if resource.InstanceState.ID != tt.wantID || resource.InstanceState.Attributes["id"] != tt.wantID {
				t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, tt.wantID)
			}
			if resource.ResourceName != terraformutils.TfSanitize(tt.wantName) {
				t.Fatalf("resource name = %q, want %q", resource.ResourceName, terraformutils.TfSanitize(tt.wantName))
			}
			if resource.InstanceInfo.Type != tt.wantType {
				t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, tt.wantType)
			}
		})
	}
}

func TestAzureADTagsReplaceFeatureBlocks(t *testing.T) {
	application, principal := &ApplicationServiceGenerator{}, &ServicePrincipalServiceGenerator{}
	for service, hook := range map[*AzureADService]func() error{&application.AzureADService: application.PostConvertHook, &principal.AzureADService: principal.PostConvertHook} {
		service.appendSimpleResource("id", "name", "azuread_example")
		blocks := []any{map[string]any{"enterprise": "true"}}
		service.Resources[0].Item = map[string]any{"tags": []any{"WindowsAzureActiveDirectoryIntegratedApp"}, "feature_tags": blocks, "features": blocks}
		if err := hook(); err != nil {
			t.Fatal(err)
		}
		if item := service.Resources[0].Item; len(item) != 1 || item["tags"] == nil {
			t.Errorf("the provider rejects more than one form of the tags: %v", item)
		}
	}
}

func TestAzureADAppendResourceRequiresImportIDs(t *testing.T) {
	tests := []struct {
		name    string
		append  func() error
		wantErr string
	}{
		{
			name: "application nil resource",
			append: func() error {
				return (&ApplicationServiceGenerator{}).appendDirectoryObject("application", nil)
			},
			wantErr: "resource is nil",
		},
		{
			name: "application id",
			append: func() error {
				return (&ApplicationServiceGenerator{}).appendDirectoryObject("application", &directoryObject{})
			},
			wantErr: "missing id",
		},
		{
			name: "group id",
			append: func() error {
				return (&GroupServiceGenerator{}).appendDirectoryObject("group", &directoryObject{})
			},
			wantErr: "missing id",
		},
		{
			name: "service principal id",
			append: func() error {
				return (&ServicePrincipalServiceGenerator{}).appendDirectoryObject("service_principal", &directoryObject{})
			},
			wantErr: "missing id",
		},
		{
			name: "user id",
			append: func() error {
				return (&UserServiceGenerator{}).appendDirectoryObject("user", &directoryObject{})
			},
			wantErr: "missing id",
		},
		{
			name: "app role principal id",
			append: func() error {
				return (&AppRoleAssignmentServiceGenerator{}).appendResource(&appRoleAssignment{ID: "assignment-id"})
			},
			wantErr: "missing principalId",
		},
		{
			name: "app role target id",
			append: func() error {
				return (&AppRoleAssignmentServiceGenerator{}).appendResource(&appRoleAssignment{
					PrincipalID: "principal-id", ID: "assignment-id",
				})
			},
			wantErr: "missing resourceId",
		},
		{
			name: "app role assignment id",
			append: func() error {
				return (&AppRoleAssignmentServiceGenerator{}).appendResource(&appRoleAssignment{PrincipalID: "principal-id"})
			},
			wantErr: "missing id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.append()
			if err == nil {
				t.Fatal("expected missing import ID error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want %q", err, tt.wantErr)
			}
		})
	}
}
