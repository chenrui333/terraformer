// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type ChannelGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *ChannelGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	channels, err := listAll(client.Project().Channels().Get(),
		func(page *platform.ChannelPagedQueryResponse) ([]platform.Channel, int) {
			return page.Results, page.Limit
		},
		func(object platform.Channel) string { return object.ID })
	if err != nil {
		return err
	}
	for _, channel := range channels {
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			channel.ID, channel.Key, "commercetools_channel", "commercetools", nil,
		))
	}
	return nil
}
