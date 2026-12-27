// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type AlertChannelGenerator struct {
	NewRelicService
}

func (g *AlertChannelGenerator) createAlertChannelResources(client *apiClient) error {
	alertChannels, err := client.Alerts.ListChannels()
	if err != nil {
		return err
	}

	for _, channel := range alertChannels {
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			fmt.Sprintf("%d", channel.ID),
			fmt.Sprintf("%s-%d", normalizeResourceName(channel.Name), channel.ID),
			"newrelic_alert_channel",
			g.ProviderName,
			[]string{},
		))
	}

	return nil
}

func (g *AlertChannelGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	err = g.createAlertChannelResources(client)
	if err != nil {
		return err
	}

	return nil
}

// skipChannelCredentials drops channels with a credential. Webhook URLs and
// payloads can contain one. Every channel argument forces a replacement, so
// none of them can be left out.
func (s *NewRelicService) skipChannelCredentials() error {
	return s.SkipRefreshed(importreport.ReasonCredential, "newrelic_alert_channel", "its key, webhook URL or webhook payload would be written to configuration and state",
		terraformutils.HoldsAny("config.base_url", "config.key", "config.payload_string"))
}

func (g *AlertChannelGenerator) PostConvertHook() error {
	return g.skipChannelCredentials()
}
