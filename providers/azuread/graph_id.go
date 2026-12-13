// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

const (
	applicationPath      = "/applications/"
	groupPath            = "/groups/"
	userPath             = "/users/"
	servicePrincipalPath = "/servicePrincipals/"
	assignmentPath       = "/appRoleAssignedTo/"
)

func graphPath(kind string) string {
	switch kind {
	case "application":
		return applicationPath
	case "group":
		return groupPath
	case "user":
		return userPath
	case "service_principal", "app_role_assignment":
		return servicePrincipalPath
	default:
		return ""
	}
}

func validGraphID(kind, id string) bool {
	prefix := graphPath(kind)
	if prefix == "" {
		return false
	}
	object, ok := strings.CutPrefix(id, prefix)
	if !ok {
		return false
	}
	if kind == "app_role_assignment" {
		var assignment string
		object, assignment, ok = strings.Cut(object, assignmentPath)
		if !ok || assignment == "" || strings.ContainsAny(assignment, "/?#") {
			return false
		}
	}
	return object != "" && !strings.ContainsAny(object, "/?#")
}

func (AzureADProvider) ValidateImportPlan(services map[string][]terraformutils.Resource) error {
	for _, resources := range services {
		for i := range resources {
			r := &resources[i]
			if r.InstanceInfo == nil || r.InstanceState == nil || !validGraphID(strings.TrimPrefix(r.InstanceInfo.Type, "azuread_"), r.InstanceState.ID) {
				return fmt.Errorf("invalid or legacy AzureAD ID; keep the old plan and regenerate with terraformer plan azuread in a new directory using Microsoft Graph paths")
			}
		}
	}
	return nil
}

func (AzureADProvider) ValidateFilters(raw, _ []string) error {
	_, err := graphFilters(raw)
	return err
}

func (az *AzureADService) ParseFilters(raw []string) error {
	filters, err := graphFilters(raw)
	if err != nil {
		return err
	}
	az.Filter = filters
	return nil
}

func graphFilters(raw []string) ([]terraformutils.ResourceFilter, error) {
	filters, err := terraformutils.ParseFilters(raw)
	if err != nil {
		return nil, err
	}
	for i := range filters {
		f := &filters[i]
		if f.ServiceName != "" {
			f.ServiceName = strings.TrimPrefix(f.ServiceName, "azuread_")
			if f.ServiceName == "" {
				return nil, fmt.Errorf("AzureAD filter requires a resource type after azuread_")
			}
			if graphPath(f.ServiceName) == "" {
				return nil, fmt.Errorf("unsupported AzureAD filter service; see terraformer import azuread list")
			}
		}
		if f.FieldPath != "id" {
			continue
		}
		for _, id := range f.AcceptableValues {
			if f.ServiceName == "" {
				if validGraphID("application", id) || validGraphID("group", id) || validGraphID("user", id) || validGraphID("service_principal", id) || validGraphID("app_role_assignment", id) {
					continue
				}
			} else if validGraphID(f.ServiceName, id) {
				continue
			}
			return nil, fmt.Errorf("AzureAD ID filters require Microsoft Graph paths; regenerate old plans in a new directory")
		}
	}
	return filters, nil
}

func (az *AppRoleAssignmentServiceGenerator) assignmentParentSelected(id string) bool {
	for _, filter := range az.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable("app_role_assignment") {
			continue
		}
		matched := false
		for _, value := range filter.AcceptableValues {
			if strings.HasPrefix(value, servicePrincipalPath+id+assignmentPath) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}
