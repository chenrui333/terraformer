// SPDX-License-Identifier: Apache-2.0

package logzio

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/zclconf/go-cty/cty"
)

func TestLogzioProviderInitRequiresArgs(t *testing.T) {
	provider := LogzioProvider{
		apiToken: "old-token",
		baseURL:  "https://old.example.com",
	}

	if err := provider.Init([]string{"token"}); err == nil {
		t.Fatal("expected missing base URL error")
	}
	if provider.apiToken != "" {
		t.Fatalf("apiToken = %q, want empty after failed init", provider.apiToken)
	}
	if provider.baseURL != "" {
		t.Fatalf("baseURL = %q, want empty after failed init", provider.baseURL)
	}
}

func TestLogzioProviderInitStoresArgs(t *testing.T) {
	var provider LogzioProvider

	if err := provider.Init([]string{"token", "https://api.logz.io"}); err != nil {
		t.Fatalf("expected Init to succeed: %v", err)
	}
	if provider.apiToken != "token" {
		t.Fatalf("apiToken = %q, want token", provider.apiToken)
	}
	if provider.baseURL != "https://api.logz.io" {
		t.Fatalf("baseURL = %q, want https://api.logz.io", provider.baseURL)
	}
}

func TestAlertsV2DiscoveryAndRefreshScope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v2/alerts" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `[{"id":123,"title":"Traffic"},{"id":9223372036854775806,"title":"Traffic"},{"title":"No ID"}]`)
	}))
	defer server.Close()

	var provider LogzioProvider
	if err := provider.Init([]string{"test-token", server.URL}); err != nil {
		t.Fatal(err)
	}
	config := provider.GetConfig()
	if !config.RawEquals(cty.ObjectVal(map[string]cty.Value{
		"api_token":      cty.StringVal("test-token"),
		"custom_api_url": cty.StringVal(server.URL),
	})) {
		t.Fatal("refresh must use the discovery token and the plugin's custom_api_url")
	}
	if strings.Contains(fmt.Sprint(provider.GetProviderData()), "test-token") {
		t.Fatal("API token leaked to generated provider data")
	}

	for _, filter := range []string{"", "alert=9223372036854775806", "Type=alert_v2;Name=id;Value=9223372036854775806"} {
		if err := provider.InitService("alerts", false); err != nil {
			t.Fatal(err)
		}
		service := provider.GetService()
		if filter != "" {
			if err := service.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		if err := service.InitResources(); err != nil {
			t.Fatal(err)
		}
		service.InitialCleanup()
		got := service.GetResources()
		if filter == "" {
			if len(got) != 2 || got[0].InstanceState.ID != "123" || got[0].ResourceName == got[1].ResourceName {
				t.Fatalf("expected unique addresses for two valid alert IDs, got %+v", got)
			}
			got = got[1:]
		}
		if len(got) != 1 || got[0].InstanceInfo.Type != "logzio_alert_v2" || got[0].InstanceState.ID != "9223372036854775806" {
			t.Fatalf("filter %q: expected decimal v2 read ID, got %+v", filter, got)
		}
	}
}

func TestAlertQueriesAreLiteralBeforeEndpointConnections(t *testing.T) {
	g := &AlertsGenerator{}
	alert := terraformutils.NewSimpleResource("12", "traffic", "logzio_alert_v2", "logzio", nil)
	component := map[string]interface{}{"query_string": "service:${name} %{field}"}
	alert.Item = map[string]interface{}{
		"sub_components":               []interface{}{component},
		"alert_notification_endpoints": []interface{}{"18"},
	}
	g.Resources = []terraformutils.Resource{alert}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	endpoint := terraformutils.NewResource("18", "notify", "logzio_endpoint", "logzio", map[string]string{"id": "18"}, nil, nil)
	terraformutils.ConnectServices(map[string][]terraformutils.Resource{
		"alerts": g.Resources, "alert_notification_endpoints": {endpoint},
	}, true, (LogzioProvider{}).GetResourceConnections())
	if component["query_string"] != "service:$${name} %%{field}" {
		t.Fatalf("query template not escaped: %v", component)
	}
	if got := alert.Item["alert_notification_endpoints"].([]interface{})[0]; got != "${data.terraform_remote_state.alert_notification_endpoints.outputs.logzio_endpoint_tfer--notify_id}" {
		t.Fatalf("endpoint reference = %v", got)
	}
}

func TestAlertsGeneratorReturnsClientError(t *testing.T) {
	generator := &AlertsGenerator{}
	generator.SetArgs(map[string]interface{}{
		"api_token": "",
		"base_url":  "https://api.logz.io",
	})

	err := generator.InitResources()
	if err == nil {
		t.Fatal("expected client setup error")
	}
	if !strings.Contains(err.Error(), "API token not defined") {
		t.Fatalf("expected API token error, got %q", err)
	}
}

func TestAlertNotificationEndpointsGeneratorReturnsClientError(t *testing.T) {
	generator := &AlertNotificationEndpointsGenerator{}
	generator.SetArgs(map[string]interface{}{
		"api_token": "token",
		"base_url":  "",
	})

	err := generator.InitResources()
	if err == nil {
		t.Fatal("expected client setup error")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "base url not defined") {
		t.Fatalf("expected base URL error, got %q", err)
	}
}
