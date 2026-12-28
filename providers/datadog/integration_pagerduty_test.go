// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The client has no operation for this list, but its limits apply too.
func TestPagerDutyDiscoveryWaitsForItsRateLimit(t *testing.T) {
	for _, service := range []string{"integration_pagerduty", "integration_pagerduty_service_object"} {
		requests := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/integration/pagerduty" || r.Header.Get("DD-API-KEY") != "fixture-api" || r.Header.Get("DD-APPLICATION-KEY") != "fixture-app" {
				t.Errorf("unexpected request %s", r.URL.Path)
			}
			if requests++; requests == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write([]byte(`{"subdomain":"demo","services":[{"service_name":"checkout"}]}`))
		}))
		var p DatadogProvider
		if err := p.Init([]string{"fixture-api", "fixture-app", server.URL, "false"}); err != nil {
			t.Fatal(err)
		}
		p.datadogClient.Cfg.RetryConfiguration.BackOffBase = 0
		if err := p.InitService(service, false); err != nil {
			t.Fatal(err)
		}
		err := p.GetService().InitResources()
		server.Close()
		if err != nil || len(p.GetService().GetResources()) != 1 || requests != 2 {
			t.Errorf("%s: got %d resources in %d requests, %v", service, len(p.GetService().GetResources()), requests, err)
		}
	}
}
