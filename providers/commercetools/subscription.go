// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/labd/commercetools-go-sdk/platform"
)

type SubscriptionGenerator struct {
	CommercetoolsService
}

// InitResources generates Terraform Resources from Commercetools API
func (g *SubscriptionGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	subscriptions, err := listAll(client.Project().Subscriptions().Get(),
		func(page *platform.SubscriptionPagedQueryResponse) ([]platform.Subscription, int) {
			return page.Results, page.Limit
		},
		func(object platform.Subscription) string { return object.ID })
	if err != nil {
		return err
	}
	for _, subscription := range subscriptions {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			subscription.ID,
			stringValue(subscription.Key),
			"commercetools_subscription",
			"commercetools",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		))
	}
	return nil
}
