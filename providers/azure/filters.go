// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"fmt"
	"net/url"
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
		f.ServiceName = strings.TrimPrefix(f.ServiceName, "azurerm_")
		if f.ServiceName == "storage_blob" && f.FieldPath == "id" {
			for _, id := range f.AcceptableValues {
				u, err := url.Parse(id)
				if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
					return nil, fmt.Errorf("storage_blob filters require an HTTPS URL without credentials or query parameters; quote the full ID in single quotes")
				}
			}
		}
		if f.ServiceName == "storage_container" && f.FieldPath == "id" {
			for _, id := range f.AcceptableValues {
				if !strings.HasPrefix(id, "/subscriptions/") {
					return nil, fmt.Errorf("storage_container filters require a full ARM container ID instead of a URL; regenerate the plan in a new directory")
				}
			}
		}
	}
	return filters, nil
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
