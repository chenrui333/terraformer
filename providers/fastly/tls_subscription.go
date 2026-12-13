// SPDX-License-Identifier: Apache-2.0

package fastly

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/fastly/go-fastly/v19/fastly"
)

type TLSSubscriptionGenerator struct {
	FastlyService
}

func (g *TLSSubscriptionGenerator) InitResources() error {
	subscriptions := g.selected("tls_subscription", "")
	activations := g.selected("tls_activation", "")
	if !subscriptions && !activations {
		return nil
	}
	client, err := fastly.NewClient(g.Args["api_key"].(string))
	if err != nil {
		return err
	}
	ctx := context.Background()
	// Fastly creates activations automatically for subscriptions. Even an
	// activation-only import needs this inventory to avoid claiming them.
	managedDomains := make(map[string]bool)
	for page := 1; ; page++ {
		list, err := client.ListTLSSubscriptions(ctx, &fastly.ListTLSSubscriptionsInput{PageNumber: page, PageSize: 100})
		if err != nil {
			return err
		}
		if len(list) == 0 {
			break
		}
		for _, sub := range list {
			if activations {
				for _, domain := range sub.Domains {
					managedDomains[domain.ID] = true
				}
			}
			if subscriptions && sub.ID != "" {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(sub.ID, sub.ID, "fastly_tls_subscription", "fastly", nil))
			}
		}
	}
	if !activations {
		return nil
	}
	for page := 1; ; page++ {
		list, err := client.ListTLSActivations(ctx, &fastly.ListTLSActivationsInput{PageNumber: page, PageSize: 100})
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return nil
		}
		for _, a := range list {
			if a.ID == "" || a.Domain == nil || a.Domain.ID == "" || managedDomains[a.Domain.ID] {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(a.ID, a.ID, "fastly_tls_activation", "fastly", nil))
		}
	}
}
