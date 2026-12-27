// SPDX-License-Identifier: Apache-2.0

package mackerel

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
	mackerelapi "github.com/mackerelio/mackerel-client-go"
)

func TestChannelsWithURLsAreNotImported(t *testing.T) {
	events := []string{"alert"}
	channels := []*mackerelapi.Channel{
		{ID: "mail", Type: "email", Events: &events},
		{ID: "slack", Type: "slack", URL: "https://hooks.slack.com/" + credentialtest.Canary},
		{ID: "hook", Type: "webhook", URL: "https://example.com/" + credentialtest.Canary},
		{ID: "teams", Type: "microsoft-teams"},
		{ID: "quiet", Type: "email"},
		{ID: "chat", Type: "google-chat", URL: "https://chat.googleapis.com/" + credentialtest.Canary},
	}
	for _, tc := range []struct{ filter, refused string }{
		{"", ""}, {"channel=mail", ""}, {"channel=slack", "slack"}, {"channel=hook", "hook"}, {"channel=chat", "chat"},
		{"channel=teams", "teams"}, {"channel=quiet", "quiet"},
	} {
		var g ChannelGenerator
		g.ProviderName = "mackerel"
		if tc.filter != "" {
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
		}
		resources, err := g.createResources(channels)
		if tc.refused != "" {
			if err == nil || !strings.Contains(err.Error(), `mackerel_channel "`+tc.refused+`"`) || strings.Contains(err.Error(), credentialtest.Canary) {
				t.Errorf("filter %q: error = %v, want a refusal", tc.filter, err)
			}
			continue
		}
		if err != nil || len(resources) != 1 || resources[0].InstanceState.ID != "mail" {
			t.Errorf("filter %q: got %v, %v, want the email channel", tc.filter, resources, err)
		}
	}
}

func TestMonitorsWithPrivateHeadersAreNotImported(t *testing.T) {
	const monitor = "mackerel_monitor"
	external := func(headers map[string]string) map[string]any {
		return map[string]any{"name": "site", "external": []map[string]any{{"url": "https://example.com", "headers": headers}}}
	}
	credentialtest.Run(t, "mackerel", func() terraformutils.ServiceGenerator { return &MonitorGenerator{} }, []credentialtest.Case{
		{Name: "authorization", Type: monitor, Skipped: true, Item: external(map[string]string{"Cache-Control": "no-cache", "Authorization": credentialtest.Canary})},
		{Name: "unknown header", Type: monitor, Skipped: true, Item: external(map[string]string{"X-Custom": credentialtest.Canary})},
		{Name: "default header", Type: monitor, Item: external(map[string]string{"cache-control": "no-cache"})},
		{Name: "no headers", Type: monitor, Item: external(nil)},
		{Name: "host metric", Type: monitor, Item: map[string]any{"name": "cpu", "host_metric": []map[string]any{{"metric": "cpu%"}}}},
	})
}
