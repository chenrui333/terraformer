// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
)

// The API reference documents no page parameter for these lists. A server that
// ignores it returns the whole list every time.
func TestLoadBalancingLists(t *testing.T) {
	for kind, load := range map[string]func(*LoadBalancingGenerator, context.Context, *cf.API) error{
		"load_balancers": func(g *LoadBalancingGenerator, ctx context.Context, api *cf.API) error {
			return g.appendLoadBalancerResources(ctx, api, cf.Zone{ID: "zone", Name: "example.org"})
		},
		"pools": func(g *LoadBalancingGenerator, ctx context.Context, api *cf.API) error {
			return g.appendLoadBalancerPoolResources(ctx, api, "account")
		},
		"monitors": func(g *LoadBalancingGenerator, ctx context.Context, api *cf.API) error {
			return g.appendLoadBalancerMonitorResources(ctx, api, "account")
		},
	} {
		for _, tc := range []struct {
			count int
			size  int // of a page, or 0 for a list without pages
		}{{0, 0}, {50, 0}, {60, 0}, {60, 50}, {60, 25}} {
			t.Run(fmt.Sprintf("%s/%d/size=%d", kind, tc.count, tc.size), func(t *testing.T) {
				lists := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if !strings.HasSuffix(r.URL.Path, "/"+kind) {
						id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
						_, _ = strings.NewReader(`{"success":true,"result":{"id":"` + id + `"}}`).WriteTo(w)
						return
					}
					if lists++; lists > 4 {
						t.Error("kept requesting a repeated page")
						w.WriteHeader(http.StatusForbidden)
						return
					}
					items := make([]map[string]string, tc.count)
					for i := range items {
						items[i] = map[string]string{"id": fmt.Sprintf("id-%d", i)}
					}
					response := map[string]any{"success": true}
					if tc.size > 0 {
						page, _ := strconv.Atoi(r.URL.Query().Get("page"))
						response["result_info"] = map[string]int{"page": page, "total_pages": (tc.count + tc.size - 1) / tc.size}
						items = items[min((page-1)*tc.size, len(items)):min(page*tc.size, len(items))]
					}
					response["result"] = items
					_ = json.NewEncoder(w).Encode(response)
				}))
				defer server.Close()
				api, err := cf.NewWithAPIToken("test-token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
				if err != nil {
					t.Fatal(err)
				}
				var g LoadBalancingGenerator
				if err := load(&g, t.Context(), api); err != nil {
					t.Fatal(err)
				}
				if len(g.Resources) != tc.count {
					t.Fatalf("got %d objects, want %d", len(g.Resources), tc.count)
				}
			})
		}
	}
}
