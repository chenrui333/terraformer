// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
)

// limitedCloudflare answers after a delay. It counts the requests of the last
// five minutes and blocks for five minutes if there are more than allowed.
type limitedCloudflare struct {
	delay   time.Duration
	mu      sync.Mutex
	recent  []time.Time
	blocked time.Time
	total   int
	refused int
	running int
	peak    int
}

func (s *limitedCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	now := time.Now()
	s.total++
	s.running++
	s.peak = max(s.peak, s.running)
	for len(s.recent) != 0 && now.Sub(s.recent[0]) >= limitWindow {
		s.recent = s.recent[1:]
	}
	s.recent = append(s.recent, now)
	if len(s.recent) > requestLimit && !s.blocked.After(now) {
		s.blocked = now.Add(limitWindow)
	}
	wait := s.blocked.Sub(now)
	if wait > 0 {
		s.refused++
	}
	s.mu.Unlock()
	time.Sleep(s.delay)
	w.Header().Set("Content-Type", "application/json")
	if wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"success":false,"errors":[{"code":10000,"message":"rate limited"}]}`)
	} else {
		var result any // The other settings do not exist.
		if _, id, ok := strings.Cut(r.URL.Path, "/settings/"); ok && !strings.Contains(id, "/") {
			result = map[string]any{"id": id, "editable": true, "modified_on": "2026-05-17T12:00:00Z", "value": "on"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
	}
	s.mu.Lock()
	s.running--
	s.mu.Unlock()
}

func readZones(t *testing.T, server *limitedCloudflare, count int) *SettingsGenerator {
	t.Helper()
	network := httptest.NewTestServer(t, server)
	client := &http.Client{Transport: pacedTransport{network.Client().Transport, new(pacer)}}
	api, err := cf.NewWithAPIToken("token", cf.BaseURL(network.URL), cf.HTTPClient(client))
	if err != nil {
		t.Fatal(err)
	}
	zones := make([]cf.Zone, count)
	for i := range zones {
		zones[i] = cf.Zone{ID: fmt.Sprint("zone-", i), Name: "example.com"}
	}
	g := &SettingsGenerator{}
	if err := g.appendZones(t.Context(), api, zones); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestZoneSettingsStayBelowTheLimit(t *testing.T) {
	const zones, requests = 100, 33
	synctest.Test(t, func(t *testing.T) {
		server := &limitedCloudflare{delay: 100 * time.Millisecond}
		start := time.Now()
		g := readZones(t, server, zones)
		waited := time.Since(start)
		if server.refused != 0 || server.total != zones*requests || server.peak != parallelZones {
			t.Errorf("%d requests, %d refused, up to %d at once", server.total, server.refused, server.peak)
		}
		// Two full windows, and the rest without a wait.
		if waited < 2*limitWindow || waited > 2*limitWindow+time.Minute {
			t.Errorf("took %s", waited)
		}
		each := len(g.Resources) / zones
		if each < len(cloudflareZoneSettingImportAllowlist) || len(g.Resources)%zones != 0 {
			t.Fatalf("found %d resources in %d zones", len(g.Resources), zones)
		}
		for i, r := range g.Resources {
			first := g.Resources[i%each]
			if zone := fmt.Sprint("zone-", i/each); r.InstanceState.Attributes["zone_id"] != zone || r.InstanceInfo.Type != first.InstanceInfo.Type ||
				r.InstanceState.Attributes["setting_id"] != first.InstanceState.Attributes["setting_id"] {
				t.Fatalf("resource %d is %s of %s", i, r.InstanceInfo.Type, r.InstanceState.Attributes["zone_id"])
			}
		}
	})
}

func TestPacer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p pacer
		start := time.Now()
		spend := func(requests int) time.Duration {
			for range requests {
				time.Sleep(time.Until(p.reserve()))
			}
			return time.Since(start)
		}
		if waited := spend(requestLimit); waited != 0 {
			t.Errorf("the first window waited %s", waited)
		}
		if waited := spend(1); waited != limitWindow+windowMargin {
			t.Errorf("the next request waited %s", waited)
		}
		for _, tt := range []struct {
			policies []string
			limit    int
		}{
			// Limits of single endpoints, other windows and unknown text change nothing.
			{[]string{`"lists";q=9000;w=300`, `"default";q=9000;w=60`, "q=9000;w=300", `"default";q=many;w=300`, ""}, 0},
			{[]string{`"burst";q=100;w=60`, `"lists";q=9000;w=300, "default";q=5000;w=300`}, 5000},
			{[]string{`"default";q=1200;w=300`}, 1200},
			{[]string{`"default";w=300;q=5000`}, 5000},
		} {
			if p.learn(http.Header{"Ratelimit-Policy": tt.policies}); p.limit != tt.limit {
				t.Errorf("learned the limit %d from %q, want %d", p.limit, tt.policies, tt.limit)
			}
		}
		if before, after := time.Since(start), spend(3000); after != before {
			t.Errorf("waited %s below a higher limit", after-before)
		}
	})
}

// useNetwork sends the requests of all clients to the handler.
func useNetwork(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = httptest.NewTestServer(t, handler).Client().Transport
}

func discover(t *testing.T, p *CloudflareProvider, service string) error {
	t.Helper()
	if err := p.InitService(service, false); err != nil {
		t.Fatal(err)
	}
	return p.GetService().InitResources()
}

// The provider must give the same limiter to all of its services.
func TestServicesShareTheLimit(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "fixture-token")
	const zones = 30
	synctest.Test(t, func(t *testing.T) {
		server := &limitedCloudflare{}
		useNetwork(t, func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/zones") {
				server.ServeHTTP(w, r)
				return
			}
			result := make([]map[string]string, zones)
			for i := range result {
				result[i] = map[string]string{"id": fmt.Sprint("zone-", i), "name": fmt.Sprint(i, ".example.com")}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
		})
		p := &CloudflareProvider{}
		start := time.Now()
		for range 2 {
			if err := discover(t, p, "settings"); err != nil {
				t.Fatal(err)
			}
		}
		if server.total <= requestLimit || server.refused != 0 || time.Since(start) < limitWindow {
			t.Errorf("%d requests, %d refused, in %s", server.total, server.refused, time.Since(start))
		}
	})
}

func TestThrottlingIsRecognized(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "fixture-token")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "account")
	for _, service := range []string{"dns", "turnstile"} {
		for status, want := range map[int]bool{http.StatusTooManyRequests: true, http.StatusInternalServerError: false} {
			t.Run(fmt.Sprint(service, status), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					pages := map[string]int{}
					useNetwork(t, func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						page := r.URL.Query().Get("page")
						if pages[page]++; page == "2" {
							w.WriteHeader(status)
							_, _ = io.WriteString(w, `{"success":false,"errors":[{"code":971,"message":"wait"}]}`)
							return
						}
						_, _ = io.WriteString(w, `{"success":true,"result":[{"id":"one","name":"one","sitekey":"one"}],"result_info":{"page":1,"per_page":1,"count":1,"total_count":2,"total_pages":2}}`)
					})
					p := &CloudflareProvider{}
					if err := discover(t, p, service); err == nil || p.Throttled(err) != want {
						t.Errorf("throttled = %t: %v", !want, err)
					}
					if pages["2"] < 3 {
						t.Errorf("requested the pages %v", pages)
					}
				})
			})
		}
	}
}

// Some answers never come. The wait for the limit does not count.
func TestEachAttemptEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, headers := range []bool{false, true} {
			server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if headers {
					w.WriteHeader(http.StatusOK)
					_ = http.NewResponseController(w).Flush()
				}
				<-r.Context().Done()
			}))
			var p pacer
			for range requestLimit {
				p.reserve()
			}
			client := &http.Client{Transport: pacedTransport{pacer: &p, base: server.Client().Transport}}
			start := time.Now()
			resp, err := client.Get(server.URL)
			if err == nil {
				_, err = io.ReadAll(resp.Body)
				_ = resp.Body.Close()
			}
			if waited := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || waited != limitWindow+windowMargin+attemptTimeout {
				t.Errorf("ended after %s: %v", waited, err)
			}
		}
	})
}

func TestPauseEndsWithTheCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p pacer
		for range requestLimit {
			p.reserve()
		}
		transport := pacedTransport{pacer: &p, base: http.NewFileTransport(http.Dir(t.TempDir()))}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.invalid/", nil)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := transport.RoundTrip(req); !errors.Is(err, context.Canceled) || time.Since(start) != time.Second { //nolint:bodyclose // there is no response
			t.Errorf("stopped after %s: %v", time.Since(start), err)
		}
	})
}
