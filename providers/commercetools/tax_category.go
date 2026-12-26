// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type TaxCategoryGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *TaxCategoryGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	categories, err := listAll(client.Project().TaxCategories().Get(),
		func(page *platform.TaxCategoryPagedQueryResponse) ([]platform.TaxCategory, int) {
			return page.Results, page.Limit
		},
		func(object platform.TaxCategory) string { return object.ID })
	if err != nil {
		return err
	}
	for _, category := range categories {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			category.ID,
			stringValue(category.Key),
			"commercetools_tax_category",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
