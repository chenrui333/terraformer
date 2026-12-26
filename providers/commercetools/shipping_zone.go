// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type ShippingZoneGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *ShippingZoneGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	zones, err := listAll(client.Project().Zones().Get(),
		func(page *platform.ZonePagedQueryResponse) ([]platform.Zone, int) { return page.Results, page.Limit },
		func(object platform.Zone) string { return object.ID })
	if err != nil {
		return err
	}
	for _, zone := range zones {
		resourceName := stringValue(zone.Key)
		if resourceName == "" {
			resourceName = zone.Name
		}

		g.Resources = append(g.Resources, terraformutils.NewResource(
			zone.ID,
			resourceName,
			"commercetools_shipping_zone",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
