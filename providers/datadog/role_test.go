// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRoleDiscoveryPages(t *testing.T) {
	const first = `{"data":[{"id":"first","type":"roles"}],"meta":{"page":{"total_count":2}}}`
	const second = `{"data":[{"id":"second","type":"roles"}],"meta":{"page":{"total_count":2}}}`
	for _, tc := range []struct {
		name, page string
		success    bool
	}{
		{"short page", second, true},
		{"empty page", `{"data":[],"meta":{"page":{"total_count":2}}}`, false},
		{"missing count", `{"data":[]}`, false},
		{"inconsistent count", strings.Replace(second, ":2", ":1", 1), false},
		{"repeated id", first, false},
		{"missing id", strings.Replace(second, "second", "", 1), false},
		{"access denied", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Query().Get("page[number]") {
				case "0":
					fmt.Fprint(w, first)
				case "1":
					if tc.page == "" {
						http.Error(w, "denied", http.StatusForbidden)
						return
					}
					fmt.Fprint(w, tc.page)
				default:
					t.Error("unexpected page")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			g := RoleGenerator{newDashboardingTestService(server, nil)}
			err := g.InitResources()
			if tc.success {
				if err != nil || len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "first" || g.Resources[1].InstanceState.ID != "second" {
					t.Fatalf("incomplete role discovery: %d roles, %v", len(g.Resources), err)
				}
			} else if err == nil || len(g.Resources) != 0 {
				t.Fatalf("partial role inventory: %d roles, %v", len(g.Resources), err)
			}
		})
	}
}

func TestDatadogEndpointCredentialRedaction(t *testing.T) {
	for i, endpoint := range []string{"https://user:canary@host", "https://host?token=canary", "https://host#canary", "https://%canary", "canary", "https://host/canary", "https://%zzcanary"} {
		var p DatadogProvider
		if err := p.Init([]string{"test", "test", endpoint}); err == nil || strings.Contains(err.Error(), "canary") {
			t.Fatalf("case %d: unsafe endpoint accepted or leaked to diagnostics", i)
		}
	}
}
