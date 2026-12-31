// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Some limits of GitLab name only the time to wait. The client of the service
// must follow it, but not for a day.
func TestRetryAfter(t *testing.T) {
	for name, tt := range map[string]struct {
		after    string
		failures int
		requests int
		waited   time.Duration
	}{
		"a minute":       {"60", 1, 3, time.Minute},
		"a day":          {"86400", 100, 2, 0},
		"without an end": {"60", 100, 7, 5 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			previous := http.DefaultTransport
			defer func() { http.DefaultTransport = previous }()
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				http.DefaultTransport = httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch requests++; {
					case requests == 1:
						w.Header().Set("X-Next-Page", "2")
						_, _ = w.Write([]byte(`[{"id":1}]`))
					case r.URL.Query().Get("page") != "2":
						t.Errorf("lost the page: %s", r.URL)
					case requests <= 1+tt.failures:
						w.Header().Set("Retry-After", tt.after)
						w.WriteHeader(http.StatusTooManyRequests)
					default:
						_, _ = w.Write([]byte(`[{"id":2}]`))
					}
				})).Client().Transport
				var service GitLabService
				service.SetArgs(map[string]any{"token": "token", "base_url": gitLabDefaultURL})
				client, err := service.createClient()
				if err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				groups, err := listSubgroups(t.Context(), client, "group")
				waited := time.Since(start)
				if recovers := tt.failures == 1; (err == nil) != recovers || recovers && len(groups) != 2 {
					t.Errorf("found %d groups: %v", len(groups), err)
				}
				if err != nil && !new(GitLabProvider).Throttled(err) {
					t.Errorf("not reported as throttling: %v", err)
				}
				// The client adds up to 300 ms to each wait.
				if requests != tt.requests || waited < tt.waited || waited > tt.waited+5*time.Second {
					t.Errorf("%d requests in %s, want %d in %s", requests, waited, tt.requests, tt.waited)
				}
			})
		})
	}
}

func TestWaitEndsWithTheCommand(t *testing.T) {
	for _, service := range []string{"groups", "projects"} {
		t.Run(service, func(t *testing.T) {
			previous := http.DefaultTransport
			defer func() { http.DefaultTransport = previous }()
			synctest.Test(t, func(t *testing.T) {
				http.DefaultTransport = httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Retry-After", "60")
					w.WriteHeader(http.StatusTooManyRequests)
				})).Client().Transport
				p := GitLabProvider{group: "group", token: "token", baseURL: gitLabDefaultURL}
				if err := p.InitService(service, false); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				time.AfterFunc(time.Second, cancel)
				p.GetService().(interface{ UseContext(context.Context) }).UseContext(ctx)
				start := time.Now()
				if err := p.GetService().InitResources(); !errors.Is(err, context.Canceled) || time.Since(start) != time.Second {
					t.Errorf("stopped after %s: %v", time.Since(start), err)
				}
			})
		})
	}
}

// Without --include-subgroups, a failed check for subgroups is only reported.
func TestInterruptedCheckForSubgroups(t *testing.T) {
	for _, service := range []string{"groups", "projects"} {
		t.Run(service, func(t *testing.T) {
			previous := http.DefaultTransport
			defer func() { http.DefaultTransport = previous }()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				http.DefaultTransport = httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch {
					case strings.HasSuffix(r.URL.Path, "/descendant_groups"):
						w.Header().Set("Retry-After", "60")
						w.WriteHeader(http.StatusTooManyRequests)
						time.AfterFunc(time.Second, cancel)
					case strings.HasSuffix(r.URL.Path, "/groups/group"):
						_, _ = w.Write([]byte(`{"id":1,"full_path":"group"}`))
					default:
						_, _ = w.Write([]byte(`[]`))
					}
				})).Client().Transport
				p := GitLabProvider{group: "group", token: "token", baseURL: gitLabDefaultURL}
				if err := p.InitService(service, false); err != nil {
					t.Fatal(err)
				}
				var skips importreport.Skips
				p.GetService().(interface{ CollectSkips(*importreport.Skips) }).CollectSkips(&skips)
				p.GetService().(interface{ UseContext(context.Context) }).UseContext(ctx)
				if err := p.GetService().InitResources(); !errors.Is(err, context.Canceled) || len(skips.All()) != 0 {
					t.Errorf("got %v and %+v", err, skips.All())
				}
			})
		})
	}
}
