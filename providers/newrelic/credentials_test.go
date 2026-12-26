// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestAlertChannelsWithCredentialsAreNotImported(t *testing.T) {
	const channel = "newrelic_alert_channel"
	config := func(field, value string) map[string]any {
		return map[string]any{"name": "ops", "config": []map[string]any{{field: value}}}
	}
	cases := []credentialtest.Case{
		{Name: "key", Type: channel, Skipped: true, Item: config("key", credentialtest.Canary)},
		{Name: "webhook URL", Type: channel, Skipped: true, Item: config("base_url", "https://example.com/"+credentialtest.Canary)},
		{Name: "webhook payload", Type: channel, Skipped: true, Item: config("payload_string", `{"token":"`+credentialtest.Canary+`"}`)},
		{Name: "route", Type: channel, Item: config("route_key", "platform")},
		{Name: "email", Type: channel, Item: config("recipients", "ops@example.com")},
	}
	// Both services discover channels.
	credentialtest.Run(t, "newrelic", func() terraformutils.ServiceGenerator { return &AlertChannelGenerator{} }, cases)
	credentialtest.Run(t, "newrelic", func() terraformutils.ServiceGenerator { return &AlertGenerator{} }, cases)
}
