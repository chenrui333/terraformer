// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type zoneTransport func(http.ResponseWriter, *http.Request)

func (serve zoneTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	serve(w, req)
	return w.Result(), nil
}

func TestZoneDiscoveryRespectsAccountBeforeReadingConfiguration(t *testing.T) {
	// Exercise InitResources, including the account lookup and each service's
	// first zone read. The SDK takes its HTTP client from http.DefaultClient.
	t.Setenv("CLOUDFLARE_API_TOKEN", "fixture-token")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "selected")
	original := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = original })
	services := (&CloudflareProvider{}).GetSupportedService()
	for _, name := range []string{
		"certificates", "email_routing", "firewall", "load_balancing", "logpush",
		"network_edge", "page_rule", "security", "settings", "waiting_room", "workers",
	} {
		t.Run(name, func(t *testing.T) {
			denied := false
			http.DefaultClient = &http.Client{Transport: zoneTransport(func(w http.ResponseWriter, req *http.Request) {
				path := strings.TrimPrefix(req.URL.Path, "/client/v4")
				switch {
				case strings.HasPrefix(path, "/accounts/selected/"):
					writeCloudflareSecurityTestResponse(t, w, []any{}, nil)
				case path == "/zones":
					writeCloudflareSecurityTestResponse(t, w, []any{
						map[string]any{"id": "foreign", "name": "foreign.test", "account": map[string]string{"id": "other"}},
						map[string]any{"id": "unknown", "name": "unknown.test"},
						map[string]any{"id": "owned", "name": "owned.test", "account": map[string]string{"id": "selected"}},
					}, nil)
				case strings.HasPrefix(path, "/zones/owned/"):
					denied = true
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
				default:
					t.Fatalf("unexpected request outside selected account: %s", path)
				}
			})}
			err := services[name].InitResources()
			if !denied || err == nil {
				t.Fatalf("expected denied read of owned zone, attempted=%t, error=%v", denied, err)
			}
		})
	}
}
