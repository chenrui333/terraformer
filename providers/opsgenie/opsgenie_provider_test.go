// SPDX-License-Identifier: Apache-2.0

package opsgenie

import (
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/opsgenie/opsgenie-go-sdk-v2/client"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type opsgenieTransport func(*http.Request) (*http.Response, error)

func (f opsgenieTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestOpsgenieRegionalDiscoveryAndRefresh(t *testing.T) {
	t.Setenv("OPSGENIE_API_KEY", "test-key")
	t.Setenv("OPSGENIE_API_URL", "api.eu.opsgenie.com")
	var provider OpsgenieProvider
	if err := provider.Init(nil); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPSGENIE_API_URL", "api.opsgenie.com")
	cfg := provider.GetConfig()
	if !cfg.Type().HasAttribute("api_url") || cfg.GetAttr("api_url").AsString() != "api.eu.opsgenie.com" {
		t.Fatal("refresh must use the EU endpoint selected at initialization")
	}
	want := map[string]interface{}{
		"provider": map[string]interface{}{
			"opsgenie": map[string]interface{}{"api_url": "api.eu.opsgenie.com"},
		},
	}
	if !reflect.DeepEqual(provider.GetProviderData(), want) {
		t.Fatal("provider output should contain only the regional host, not credentials")
	}

	for service, path := range map[string]string{"service": "/v1/services", "team": "/v2/teams", "user": "/v2/users/"} {
		t.Run(service, func(t *testing.T) {
			if err := provider.InitService(service, false); err != nil {
				t.Fatal(err)
			}
			generator := provider.GetService()
			called := false
			config := generator.GetArgs()["config"].(*client.Config)
			config.HttpClient = &http.Client{Transport: opsgenieTransport(func(r *http.Request) (*http.Response, error) {
				called = true
				if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "api.eu.opsgenie.com" || r.URL.Path != path {
					t.Error("expected a read from the regional list endpoint")
				}
				if r.Header.Get("Authorization") != "GenieKey test-key" {
					t.Error("missing discovery credential")
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"data":[],"totalCount":0}`)),
					Request:    r,
				}, nil
			})}
			if err := generator.InitResources(); err != nil {
				t.Fatal(err)
			}
			if !called {
				t.Error("no list request")
			}
		})
	}
}

func TestOpsgenieDiscoveryDenialDoesNotLogResponse(t *testing.T) {
	t.Setenv("OPSGENIE_API_KEY", "fixture-key")
	t.Setenv("OPSGENIE_API_URL", "")
	var provider OpsgenieProvider
	if err := provider.Init(nil); err != nil {
		t.Fatal(err)
	}

	// The SDK creates a stderr logger when constructing each client.
	output, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = output
	defer func() {
		os.Stderr = stderr
		output.Close()
	}()

	const canary = "private-response-body"
	for _, service := range []string{"team", "service", "user"} {
		if err := provider.InitService(service, true); err != nil {
			t.Fatal(err)
		}
		generator := provider.GetService()
		config := generator.GetArgs()["config"].(*client.Config)
		config.HttpClient = &http.Client{Transport: opsgenieTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusForbidden,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"message":"` + canary + `"}`)),
				Request:    r,
			}, nil
		})}
		err := generator.InitResources()
		denial, ok := errors.AsType[*client.ApiError](err)
		if !ok || denial.StatusCode != http.StatusForbidden || denial.Message != canary {
			t.Fatalf("%s: expected original Opsgenie denial", service)
		}
		failure := importreport.ProviderFailure("resource discovery", err)
		if importreport.ClassifyError(failure) != importreport.CategoryAPI || strings.Contains(failure.Error(), canary) {
			t.Fatalf("%s: expected a redacted API failure", service)
		}
	}
	logs, err := os.ReadFile(output.Name())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logs), canary) || strings.Contains(string(logs), "fixture-key") {
		t.Fatal("Opsgenie SDK logged the denial body or API key")
	}
}

func TestOpsgenieEndpointSelection(t *testing.T) {
	t.Setenv("OPSGENIE_API_KEY", "test-key")
	t.Setenv("OPSGENIE_API_URL", "")
	var provider OpsgenieProvider
	if err := provider.Init(nil); err != nil {
		t.Fatal(err)
	}
	if got := provider.GetConfig().GetAttr("api_url").AsString(); got != "api.opsgenie.com" {
		t.Fatalf("default API host = %q", got)
	}
	if err := provider.Init([]string{"", "api.eu.opsgenie.com"}); err != nil {
		t.Fatal(err)
	}
	if got := provider.GetConfig().GetAttr("api_url").AsString(); got != "api.eu.opsgenie.com" {
		t.Fatalf("replayed API host = %q", got)
	}
	for _, host := range []string{"https://api.opsgenie.com", "api.opsgenie.com@other.invalid", "api.opsgenie.com?secret", "other.invalid"} {
		t.Setenv("OPSGENIE_API_URL", host)
		err := provider.Init(nil)
		if err == nil || strings.Contains(err.Error(), host) || provider.APIKey != "" {
			t.Fatal("an invalid API host must fail without echoing its value or retaining credentials")
		}
	}
}

func TestOpsgenieProviderInitReturnsMissingAPIKeyWithNoArgs(t *testing.T) {
	t.Setenv("OPSGENIE_API_KEY", "")
	var provider OpsgenieProvider

	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected missing API key error")
	}
	if !strings.Contains(err.Error(), "required API Key missing") {
		t.Fatalf("expected missing API key error, got %q", err)
	}
}

func TestOpsgenieProviderInitDoesNotReuseStaleAPIKey(t *testing.T) {
	t.Setenv("OPSGENIE_API_KEY", "")
	provider := OpsgenieProvider{APIKey: "old-key"}

	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected missing API key error")
	}
	if provider.APIKey != "" {
		t.Fatalf("APIKey = %q, want empty after failed init", provider.APIKey)
	}
}

func TestOpsgenieProviderInitUsesEnvAPIKey(t *testing.T) {
	t.Setenv("OPSGENIE_API_KEY", "env-key")
	var provider OpsgenieProvider

	if err := provider.Init(nil); err != nil {
		t.Fatalf("expected Init to succeed: %v", err)
	}
	if provider.APIKey != "env-key" {
		t.Fatalf("APIKey = %q, want env-key", provider.APIKey)
	}
}

func TestOpsgenieProviderInitPrefersArgAPIKey(t *testing.T) {
	t.Setenv("OPSGENIE_API_KEY", "env-key")
	var provider OpsgenieProvider

	if err := provider.Init([]string{"arg-key"}); err != nil {
		t.Fatalf("expected Init to succeed: %v", err)
	}
	if provider.APIKey != "arg-key" {
		t.Fatalf("APIKey = %q, want arg-key", provider.APIKey)
	}
}
