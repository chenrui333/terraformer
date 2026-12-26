// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type ProductTypeGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *ProductTypeGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	productTypes, err := listAll(client.Project().ProductTypes().Get(),
		func(page *platform.ProductTypePagedQueryResponse) ([]platform.ProductType, int) {
			return page.Results, page.Limit
		},
		func(object platform.ProductType) string { return object.ID })
	if err != nil {
		return err
	}
	for _, productType := range productTypes {
		resourceName := stringValue(productType.Key)
		if resourceName == "" {
			resourceName = normalizeResourceName(productType.Name)
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			productType.ID,
			resourceName,
			"commercetools_product_type",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
