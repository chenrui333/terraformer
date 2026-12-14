// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"fmt"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV2"

	"github.com/chenrui333/terraformer/terraformutils"
)

var (
	// RoleAllowEmptyValues ...
	RoleAllowEmptyValues = []string{}
)

// RoleGenerator ...
type RoleGenerator struct {
	DatadogService
}

func (g *RoleGenerator) createResources(roles []datadogV2.Role) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, role := range roles {
		resourceName := role.GetId()
		resource := g.createResource(resourceName)
		resource.IgnoreKeys = append(resource.IgnoreKeys, "permission.([0-9]+).name")
		resources = append(resources, resource)
	}

	return resources
}

func (g *RoleGenerator) createResource(roleID string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		roleID,
		fmt.Sprintf("role_%s", roleID),
		"datadog_role",
		"datadog",
		RoleAllowEmptyValues,
	)
}

// InitResources Generate TerraformResources from Datadog API,
// from each role create 1 TerraformResource.
// Need Role ID as ID for terraform resource
func (g *RoleGenerator) InitResources() error {
	datadogClient := g.Args["datadogClient"].(*datadog.APIClient)
	auth := g.Args["auth"].(context.Context)
	api := datadogV2.NewRolesApi(datadogClient)

	const pageSize int64 = 100
	var roles []datadogV2.Role
	var total int64
	seen := make(map[string]bool)
	for pageNumber := int64(0); ; pageNumber++ {
		resp, httpResp, err := api.ListRoles(auth, *datadogV2.NewListRolesOptionalParameters().
			WithPageSize(pageSize).
			WithPageNumber(pageNumber))
		if httpResp != nil && httpResp.Body != nil {
			_ = httpResp.Body.Close()
		}
		if err != nil {
			return err
		}
		if !resp.HasData() || resp.Meta == nil || resp.Meta.Page == nil || !resp.Meta.Page.HasTotalCount() {
			return fmt.Errorf("incomplete Datadog role response on page %d", pageNumber)
		}
		count := resp.Meta.Page.GetTotalCount()
		if pageNumber == 0 {
			total = count
		}
		if count != total || int64(len(roles)+len(resp.Data)) > total {
			return fmt.Errorf("inconsistent Datadog role count on page %d", pageNumber)
		}
		for i := range resp.Data {
			id := resp.Data[i].GetId()
			if id == "" || seen[id] {
				return fmt.Errorf("missing or duplicate Datadog role ID on page %d", pageNumber)
			}
			seen[id] = true
		}
		roles = append(roles, resp.Data...)
		// A short nonempty page is not proof that the inventory is complete.
		if int64(len(roles)) == total {
			break
		}
		if len(resp.Data) == 0 {
			return fmt.Errorf("incomplete Datadog role inventory: received %d of %d", len(roles), total)
		}
	}

	g.Resources = g.createResources(roles)
	return nil
}
