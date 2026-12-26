// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type APIExtensionGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *APIExtensionGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	extensions, err := listAll(client.Project().Extensions().Get(),
		func(page *platform.ExtensionPagedQueryResponse) ([]platform.Extension, int) {
			return page.Results, page.Limit
		},
		func(object platform.Extension) string { return object.ID })
	if err != nil {
		return err
	}
	for _, extension := range extensions {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			extension.ID,
			stringValue(extension.Key),
			"commercetools_api_extension",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
