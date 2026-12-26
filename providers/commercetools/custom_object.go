// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type CustomObjectGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *CustomObjectGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	customObjects, err := listAll(client.Project().CustomObjects().Get(),
		func(page *platform.CustomObjectPagedQueryResponse) ([]platform.CustomObject, int) {
			return page.Results, page.Limit
		},
		func(object platform.CustomObject) string { return object.ID })
	if err != nil {
		return err
	}
	for _, customObject := range customObjects {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			customObject.ID,
			customObject.Key,
			"commercetools_custom_object",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
