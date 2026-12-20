// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"context"
	"errors"

	"github.com/chenrui333/terraformer/terraformutils"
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

	// Page by ID: offsets are capped and total is only an estimate.
	request := client.Project().Channels().Get().Sort([]string{"id asc"}).Limit(500).WithTotal(false)
	var lastID string
	for {
		page, err := request.Execute(context.Background())
		if err != nil {
			return err
		}
		for _, channel := range page.Results {
			if channel.ID <= lastID {
				return errors.New("commercetools: channel IDs did not advance")
			}
			lastID = channel.ID
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				channel.ID, channel.Key, "commercetools_channel", "commercetools", nil,
			))
		}
		if len(page.Results) == 0 || len(page.Results) < page.Limit {
			return nil
		}
		request.Where([]string{"id > :lastId"}).PredicateVar(map[string][]string{"var.lastId": {lastID}})
	}
}
