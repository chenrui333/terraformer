// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type StateGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *StateGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	states, err := listAll(client.Project().States().Get(),
		func(page *platform.StatePagedQueryResponse) ([]platform.State, int) { return page.Results, page.Limit },
		func(object platform.State) string { return object.ID })
	if err != nil {
		return err
	}
	for _, state := range states {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			state.ID,
			state.Key,
			"commercetools_state",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
