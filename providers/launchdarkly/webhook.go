// SPDX-License-Identifier: Apache-2.0

package launchdarkly

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	ldapi "github.com/launchdarkly/api-client-go/v26"
)

// The API returns the signing secret and the provider copies it into state.
// Omitting only that argument would make Terraform clear it in LaunchDarkly.
const signedWebhook = "its signing secret would be written to the generated files"

type WebhookGenerator struct {
	LaunchDarklyService
}

func (g *WebhookGenerator) loadWebhooks(ctx context.Context, apiKey string) error {
	for path := "/webhooks"; path != ""; {
		webhooks := &ldapi.Webhooks{}
		if err := getLaunchDarklyAPI(ctx, apiKey, path, webhooks); err != nil {
			return err
		}

		for _, webhook := range webhooks.GetItems() {
			if webhook.GetSecret() != "" {
				if err := g.SkipResource("launchdarkly_webhook", webhook.Id, signedWebhook); err != nil {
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
		path = nextPagePath(webhooks.GetLinks())
	}
	return nil
}

func webhookResourceName(name, id string) string {
	return resourceNameWithID(name, id)
}

func (g *WebhookGenerator) InitResources() error {
	return g.loadWebhooks(g.GetArgs()["ctx"].(context.Context), g.GetArgs()["api_key"].(string))
}

// PostConvertHook drops a webhook that was signed after discovery listed it.
func (g *WebhookGenerator) PostConvertHook() error {
	kept := g.Resources[:0]
	for _, r := range g.Resources {
		if secret, _ := r.Item["secret"].(string); secret != "" {
			if err := g.SkipResource("launchdarkly_webhook", r.InstanceState.ID, signedWebhook); err != nil {
				return err
			}
			continue
		}
		kept = append(kept, r)
	}
	g.Resources = kept
	return nil
}
