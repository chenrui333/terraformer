// SPDX-License-Identifier: Apache-2.0

package launchdarkly

import (
	"context"

	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ldapi "github.com/launchdarkly/api-client-go/v27"
)

type WebhookGenerator struct {
	LaunchDarklyService
}

func (g *WebhookGenerator) loadWebhooks(ctx context.Context, apiKey string) error {
	return eachLaunchDarklyPage(ctx, apiKey, "/webhooks", func(webhooks *ldapi.Webhooks) error {
		for _, webhook := range webhooks.GetItems() {
			if webhook.GetSecret() != "" {
				if err := g.SkipResource(importreport.ReasonCredential, "launchdarkly_webhook", webhook.Id, credentials.For("launchdarkly_webhook").Reason()); err != nil {
					return err
				}
				continue
			}
			resource := terraformutils.NewResource(
				webhook.Id,
				webhookResourceName(webhook.GetName(), webhook.Id),
				"launchdarkly_webhook",
				"launchdarkly",
				map[string]string{},
				[]string{},
				map[string]interface{}{})
			g.Resources = append(g.Resources, resource)
		}
		return nil
	})
}

func webhookResourceName(name, id string) string {
	return resourceNameWithID(name, id)
}

func (g *WebhookGenerator) InitResources() error {
	return g.loadWebhooks(g.GetArgs()["ctx"].(context.Context), g.GetArgs()["api_key"].(string))
}
