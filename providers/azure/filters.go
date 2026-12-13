// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"errors"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/providers/azure/migration"
	"github.com/chenrui333/terraformer/terraformutils"
)

func (AzureProvider) ValidateFilters(raw, _ []string) error {
	_, err := azureFilters(raw)
	return err
}

func (az *AzureService) ParseFilters(raw []string) error {
	filters, err := azureFilters(raw)
	if err != nil {
		return err
	}
	az.Filter = filters
	return nil
}

func azureFilters(raw []string) ([]terraformutils.ResourceFilter, error) {
	filters, err := terraformutils.ParseFilters(raw)
	if err != nil {
		return nil, err
	}
	for i := range filters {
		f := &filters[i]
		if err := migration.CheckResource(f.ServiceName); err != nil {
			return nil, err
		}
		if f.ServiceName == "azurerm_" {
			return nil, errors.New("AzureRM filter requires a resource type after azurerm_")
		}
		f.ServiceName = strings.TrimPrefix(f.ServiceName, "azurerm_")
	}
	return filters, nil
}

func (az *AzureService) selectedID(kind, id string) bool {
	for _, filter := range az.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable(kind) && !slices.Contains(filter.AcceptableValues, id) {
			return false
		}
	}
	return true
}

// Only a filter targeting a member of the current selector restricts its
// siblings. Other selectors in the same command remain independent.
func (az *AzureService) selectedType(kind string, family ...string) bool {
	restricted := false
	for _, f := range az.Filter {
		if f.ServiceName == kind {
			return true
		}
		if slices.Contains(family, f.ServiceName) {
			restricted = true
		}
	}
	return !restricted
}
