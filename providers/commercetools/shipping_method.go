// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type ShippingMethodGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *ShippingMethodGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	zones, err := listAll(client.Project().ShippingMethods().Get(),
		func(page *platform.ShippingMethodPagedQueryResponse) ([]platform.ShippingMethod, int) {
			if page.Limit == nil {
				return page.Results, 0 // Read until a page is empty.
			}
			return page.Results, *page.Limit
		},
		func(object platform.ShippingMethod) string { return object.ID })
	if err != nil {
		return err
	}
	for _, zone := range zones {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			zone.ID,
			stringValue(zone.Key),
			"commercetools_shipping_method",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
