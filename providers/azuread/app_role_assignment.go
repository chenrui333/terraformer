// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"context"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/hashicorp/go-azure-sdk/sdk/client/msgraph"
)

type AppRoleAssignmentServiceGenerator struct {
	AzureADService
}

type appRoleAssignment struct {
	ID                   string `json:"id"`
	PrincipalID          string `json:"principalId"`
	PrincipalDisplayName string `json:"principalDisplayName"`
	PrincipalType        string `json:"principalType"`
	ResourceID           string `json:"resourceId"`
}

func (az *AppRoleAssignmentServiceGenerator) InitResources() error {
	ctx := context.Background()
	client, err := az.graphClient(ctx)
	if err != nil {
		return err
	}
	start := len(az.Resources)
	if err := az.discoverAssignments(ctx, client); err != nil {
		az.Resources = az.Resources[:start]
		return err
	}
	return nil
}

func (az *AppRoleAssignmentServiceGenerator) discoverAssignments(ctx context.Context, client *msgraph.Client) error {
	principals, err := listGraph[directoryObject](ctx, client, strings.TrimSuffix(servicePrincipalPath, "/"), "id")
	if err != nil {
		return err
	}

	for _, sp := range principals {
		parent := servicePrincipalPath + sp.ID
		if !validGraphID("service_principal", parent) {
			return fmt.Errorf("azuread_service_principal resource is missing a valid id")
		}
		if !az.assignmentParentSelected(sp.ID) {
			continue
		}

		// Graph lists appRoleAssignedTo under the resource, not the grantee.
		assignments, err := listGraph[appRoleAssignment](ctx, client, parent+strings.TrimSuffix(assignmentPath, "/"),
			"id,principalId,principalDisplayName,principalType,resourceId")
		if err != nil {
			return err
		}
		for i := range assignments {
			assignment := &assignments[i]
			if assignment.PrincipalType != "ServicePrincipal" {
				az.CountSkipped(importreport.ReasonUnsupported, "azuread_app_role_assignment", parent+assignmentPath+assignment.ID)
				continue
			}
			if assignment.ResourceID != sp.ID {
				return fmt.Errorf("app role assignment does not identify the listed resource service principal")
			}
			if err := az.appendResource(assignment); err != nil {
				return err
			}
		}
	}
	return nil
}

func (az *AppRoleAssignmentServiceGenerator) appendResource(resource *appRoleAssignment) error {
	if resource.PrincipalID == "" {
		return fmt.Errorf("azuread_app_role_assignment resource is missing principalId")
	}
	if resource.ID == "" {
		return fmt.Errorf("azuread_app_role_assignment resource is missing id")
	}
	if resource.ResourceID == "" {
		return fmt.Errorf("azuread_app_role_assignment resource is missing resourceId")
	}
	id := servicePrincipalPath + resource.ResourceID + assignmentPath + resource.ID
	az.appendSimpleResource(id, azureADQualifiedResourceName(resource.PrincipalDisplayName, id), "azuread_app_role_assignment")
	return nil
}

func (az *AppRoleAssignmentServiceGenerator) GetResourceConnections() map[string][]string {
	return map[string][]string{
		"app_role_assignment": {"id"},
	}
}
