// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type StoreGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *StoreGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	stores, err := listAll(client.Project().Stores().Get(),
		func(page *platform.StorePagedQueryResponse) ([]platform.Store, int) { return page.Results, page.Limit },
		func(object platform.Store) string { return object.ID })
	if err != nil {
		return err
	}
	for _, store := range stores {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			store.ID,
			store.Key,
			"commercetools_store",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
