// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type TypesGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *TypesGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	types, err := listAll(client.Project().Types().Get(),
		func(page *platform.TypePagedQueryResponse) ([]platform.Type, int) { return page.Results, page.Limit },
		func(object platform.Type) string { return object.ID })
	if err != nil {
		return err
	}
	for _, customType := range types {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			customType.ID,
			customType.Key,
			"commercetools_type",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
