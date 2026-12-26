// SPDX-License-Identifier: Apache-2.0

package logzio

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestEndpointsWithCredentialsAreNotImported(t *testing.T) {
	const endpoint = "logzio_endpoint"
	credentialtest.Run(t, "logzio", func() terraformutils.ServiceGenerator { return &AlertNotificationEndpointsGenerator{} }, []credentialtest.Case{
		{Name: "bigpanda", Type: endpoint, Skipped: true, Item: map[string]any{"bigpanda": []map[string]any{{"api_token": credentialtest.Canary, "app_key": "app"}}}},
		{Name: "datadog", Type: endpoint, Skipped: true, Item: map[string]any{"datadog": []map[string]any{{"api_key": credentialtest.Canary}}}},
		{Name: "opsgenie", Type: endpoint, Skipped: true, Item: map[string]any{"opsgenie": []map[string]any{{"api_key": credentialtest.Canary}}}},
		{Name: "pagerduty", Type: endpoint, Skipped: true, Item: map[string]any{"pagerduty": []map[string]any{{"service_key": credentialtest.Canary}}}},
		{Name: "servicenow", Type: endpoint, Skipped: true, Item: map[string]any{"servicenow": []map[string]any{{"username": "u", "password": credentialtest.Canary}}}},
		{Name: "victorops", Type: endpoint, Skipped: true, Item: map[string]any{"victorops": []map[string]any{{"routing_key": "r", "service_api_key": credentialtest.Canary}}}},
		{Name: "custom", Type: endpoint, Item: map[string]any{"custom": []map[string]any{{"url": "https://alerts.example.com", "method": "POST"}}}},
	})
}
