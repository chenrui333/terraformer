// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV1"
)

func TestDatadogProviderInitHandlesShortArgs(t *testing.T) {
	t.Setenv("DATADOG_API_KEY", "")
	t.Setenv("DATADOG_APP_KEY", "")
	t.Setenv("DATADOG_HOST", "")
	t.Setenv("DATADOG_VALIDATE", "false")

	var provider DatadogProvider
	if err := provider.Init(nil); err != nil {
		t.Fatalf("expected Init to accept missing optional args with validation disabled: %v", err)
	}
	if provider.validate {
		t.Fatal("validate = true, want false")
	}
}

func TestDatadogProviderInitClearsStaleOptionalState(t *testing.T) {
	t.Setenv("DATADOG_API_KEY", "")
	t.Setenv("DATADOG_APP_KEY", "")
	t.Setenv("DATADOG_HOST", "")
	t.Setenv("DATADOG_VALIDATE", "false")
	provider := DatadogProvider{
		apiKey:   "old-api-key",
		appKey:   "old-app-key",
		apiURL:   "https://old.example.com",
		validate: true,
	}

	if err := provider.Init([]string{"", "", "", ""}); err != nil {
		t.Fatalf("expected Init to accept empty args with validation disabled: %v", err)
	}
	if provider.apiKey != "" {
		t.Fatalf("apiKey = %q, want empty", provider.apiKey)
	}
	if provider.appKey != "" {
		t.Fatalf("appKey = %q, want empty", provider.appKey)
	}
	if provider.apiURL == "https://old.example.com" {
		t.Fatal("retained stale API site")
	}
	if provider.validate {
		t.Fatal("validate = true, want false")
	}
}

func TestDatadogRefreshMatchesDiscovery(t *testing.T) {
	t.Setenv("DD_HOST", "https://other.example.com")
	for _, tc := range []struct{ name, flag, env, want string }{
		{"default", "", "", "https://api.datadoghq.com"},
		{"environment", "", "https://api.datadoghq.eu/", "https://api.datadoghq.eu"},
		{"flag", "https://site.example.com:8080/", "https://api.datadoghq.eu", "https://site.example.com:8080"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATADOG_HOST", tc.env)
			var p DatadogProvider
			if err := p.Init([]string{"fixture-api", "fixture-app", tc.flag, "false"}); err != nil {
				t.Fatal(err)
			}
			site, err := p.datadogClient.Cfg.ServerURLWithContext(p.auth, "v1.MonitorsApi.ListMonitors")
			if err != nil || site != tc.want {
				t.Fatalf("discovery site = %q, want %q: %v", site, tc.want, err)
			}
			if got := p.GetConfig().GetAttr("api_url").AsString(); got != site {
				t.Fatalf("refresh site = %q, want discovery site %q", got, site)
			}
		})
	}
}

func TestDatadogDiscoveryWaitsForItsRateLimit(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if requests++; requests == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`[{"id":1,"name":"cpu","type":"metric alert","query":"q"}]`))
	}))
	t.Cleanup(server.Close)
	var p DatadogProvider
	if err := p.Init([]string{"fixture-api", "fixture-app", server.URL, "false"}); err != nil {
		t.Fatal(err)
	}
	p.datadogClient.Cfg.RetryConfiguration.BackOffBase = 0 // The response names no time to wait.
	monitors, resp, err := datadogV1.NewMonitorsApi(p.datadogClient).ListMonitors(p.auth)
	if resp != nil {
		resp.Body.Close()
	}
	if err != nil || len(monitors) != 1 || requests != 2 {
		t.Errorf("got %d monitors in %d requests, %v", len(monitors), requests, err)
	}
}

// A proxy in front of Datadog can name the time to wait in Retry-After.
func TestDatadogDiscoveryHonorsRetryAfter(t *testing.T) {
	var limited, repeated time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if limited.IsZero() {
			limited = time.Now()
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		repeated = time.Now()
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(server.Close)
	var p DatadogProvider
	if err := p.Init([]string{"fixture-api", "fixture-app", server.URL, "false"}); err != nil {
		t.Fatal(err)
	}
	p.datadogClient.Cfg.RetryConfiguration.BackOffBase = 0
	_, resp, err := datadogV1.NewMonitorsApi(p.datadogClient).ListMonitors(p.auth)
	if resp != nil {
		resp.Body.Close()
	}
	if waited := repeated.Sub(limited); err != nil || waited < time.Second {
		t.Errorf("repeated the request after %s, %v", waited, err)
	}
}

func TestInterruptEndsDatadogRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("DD-API-KEY") != "fixture-api" {
			t.Error("lost the credentials")
		}
		cancel()
		w.Header().Set("X-RateLimit-Reset", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	var p DatadogProvider
	if err := p.Init([]string{"fixture-api", "fixture-app", server.URL, "false"}); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService("monitor", false); err != nil {
		t.Fatal(err)
	}
	if service, ok := p.GetService().(interface{ UseContext(context.Context) }); ok {
		service.UseContext(ctx)
	}
	started := time.Now()
	if err := p.GetService().InitResources(); err == nil || time.Since(started) > 10*time.Second {
		t.Errorf("ended after %s with %v", time.Since(started), err)
	}
}

func TestDatadogProviderInitReturnsCredentialErrorForShortArgs(t *testing.T) {
	t.Setenv("DATADOG_API_KEY", "")
	t.Setenv("DATADOG_APP_KEY", "")
	t.Setenv("DATADOG_HOST", "")
	t.Setenv("DATADOG_VALIDATE", "")

	var provider DatadogProvider
	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected missing API key error")
	}
	if !strings.Contains(err.Error(), "api-key requirement") {
		t.Fatalf("Init error = %q, want missing API key", err)
	}
}

func TestDatadogProviderInitClearsStateOnValidateError(t *testing.T) {
	t.Setenv("DATADOG_API_KEY", "env-api-key")
	t.Setenv("DATADOG_APP_KEY", "env-app-key")
	t.Setenv("DATADOG_HOST", "https://old.example.com")
	t.Setenv("DATADOG_VALIDATE", "not-bool")
	provider := DatadogProvider{
		apiKey:   "old-api-key",
		appKey:   "old-app-key",
		apiURL:   "https://stale.example.com",
		validate: true,
	}

	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected invalid validate error")
	}
	if !strings.Contains(err.Error(), "invalid DATADOG_VALIDATE") {
		t.Fatalf("Init error = %q, want validate parse error", err)
	}
	if provider.apiKey != "" {
		t.Fatalf("apiKey = %q, want empty after failed init", provider.apiKey)
	}
	if provider.appKey != "" {
		t.Fatalf("appKey = %q, want empty after failed init", provider.appKey)
	}
	if provider.apiURL != "" {
		t.Fatalf("apiURL = %q, want empty after failed init", provider.apiURL)
	}
	if provider.validate {
		t.Fatal("validate = true, want false after failed init")
	}
	if provider.auth != nil {
		t.Fatal("auth is set, want nil after failed init")
	}
	if provider.datadogClient != nil {
		t.Fatal("datadogClient is set, want nil after failed init")
	}
}

func TestDatadogProviderAPMRetentionFilterConnections(t *testing.T) {
	connections := DatadogProvider{}.GetResourceConnections()

	assertDatadogConnection(
		t,
		connections,
		"apm_retention_filter_order",
		"apm_retention_filter",
		"filter_ids",
	)
}

func TestDatadogProviderRumRetentionFilterConnections(t *testing.T) {
	connections := DatadogProvider{}.GetResourceConnections()

	assertDatadogConnection(
		t,
		connections,
		"rum_retention_filter",
		"rum_application",
		"application_id",
	)
	assertDatadogConnection(
		t,
		connections,
		"rum_retention_filters_order",
		"rum_application",
		"application_id",
	)
}

func TestDatadogProviderSensitiveDataScannerConnections(t *testing.T) {
	connections := DatadogProvider{}.GetResourceConnections()

	assertDatadogConnection(
		t,
		connections,
		"sensitive_data_scanner_group_order",
		"sensitive_data_scanner_group",
		"group_ids",
	)
	assertDatadogConnection(
		t,
		connections,
		"sensitive_data_scanner_rule",
		"sensitive_data_scanner_group",
		"group_id",
	)
}

func TestDatadogProviderTeamRelationshipConnections(t *testing.T) {
	connections := DatadogProvider{}.GetResourceConnections()

	assertDatadogConnection(
		t,
		connections,
		"team_connection",
		"team",
		"team.id",
	)
	assertDatadogConnectionPairs(
		t,
		connections,
		"team_hierarchy_links",
		"team",
		[]string{
			"parent_team_id", "id",
			"sub_team_id", "id",
		},
	)
}

func TestDatadogProviderMonitorJSONConnections(t *testing.T) {
	connections := DatadogProvider{}.GetResourceConnections()

	assertDatadogConnectionPairs(
		t,
		connections,
		"dashboard",
		"monitor_json",
		[]string{
			"widget.alert_graph_definition.alert_id", "id",
			"widget.group_definition.widget.alert_graph_definition.alert_id", "id",
			"widget.alert_value_definition.alert_id", "id",
			"widget.group_definition.widget.alert_value_definition.alert_id", "id",
		},
	)
	assertDatadogConnection(
		t,
		connections,
		"downtime",
		"monitor_json",
		"monitor_id",
	)
	assertDatadogConnection(
		t,
		connections,
		"downtime_schedule",
		"monitor_json",
		"monitor_identifier.monitor_id",
	)
	assertDatadogConnection(
		t,
		connections,
		"service_level_objective",
		"monitor_json",
		"monitor_ids",
	)
}

func TestDatadogProviderDowntimeScheduleConnections(t *testing.T) {
	connections := DatadogProvider{}.GetResourceConnections()

	assertDatadogConnection(
		t,
		connections,
		"downtime_schedule",
		"monitor",
		"monitor_identifier.monitor_id",
	)
}

func TestDatadogProviderSyntheticsSuiteConnections(t *testing.T) {
	connections := DatadogProvider{}.GetResourceConnections()

	assertDatadogConnection(
		t,
		connections,
		"synthetics_suite",
		"synthetics_test",
		"tests.public_id",
	)
}

func assertDatadogConnection(t *testing.T, connections map[string]map[string][]string, source, target, sourceField string) {
	t.Helper()

	assertDatadogConnectionPairs(t, connections, source, target, []string{sourceField, "id"})
}

func assertDatadogConnectionPairs(t *testing.T, connections map[string]map[string][]string, source, target string, expected []string) {
	t.Helper()

	targets, ok := connections[source]
	if !ok {
		t.Fatalf("connections[%q] missing", source)
	}
	fields, ok := targets[target]
	if !ok {
		t.Fatalf("connections[%q][%q] missing", source, target)
	}
	if len(fields) != len(expected) {
		t.Fatalf("connections[%q][%q] = %v, want %v", source, target, fields, expected)
	}
	for i := range expected {
		if fields[i] != expected[i] {
			t.Fatalf("connections[%q][%q] = %v, want %v", source, target, fields, expected)
		}
	}
}

func TestDatadogThrottlingIsRecognized(t *testing.T) {
	for status, want := range map[int]bool{http.StatusTooManyRequests: true, http.StatusServiceUnavailable: false, http.StatusForbidden: false} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		var p DatadogProvider
		if err := p.Init([]string{"fixture-api", "fixture-app", server.URL, "false"}); err != nil {
			t.Fatal(err)
		}
		p.datadogClient.Cfg.RetryConfiguration.BackOffBase = 0
		_, resp, err := datadogV1.NewMonitorsApi(p.datadogClient).ListMonitors(p.auth)
		if resp != nil {
			resp.Body.Close()
		}
		server.Close()
		if err == nil || p.Throttled(err) != want {
			t.Errorf("status %d: throttled = %t: %v", status, !want, err)
		}
	}
}
