// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	oktasdk "github.com/okta/okta-sdk-golang/v9/okta"
)

// oktaPages serves two pages. A nil last reports the final page normally.
func oktaPages(t *testing.T, path, first, second string, last http.HandlerFunc) http.HandlerFunc {
	calls := 0
	return func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls > 4 {
			t.Error("kept requesting a repeated page")
			writeOktaError(t, w, http.StatusBadRequest, "too many requests")
			return
		}
		if r.URL.Path != path {
			t.Errorf("request path = %q, want %q", r.URL.Path, path)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("after") == "" {
			w.Header().Set("Link", oktaNextLink(r))
			_, _ = strings.NewReader(first).WriteTo(w)
			return
		}
		if last != nil {
			last(w, r)
			return
		}
		_, _ = strings.NewReader(second).WriteTo(w)
	}
}

func oktaNextLink(r *http.Request) string {
	return fmt.Sprintf("<%s%s?after=second>; rel=%q", testOktaRequestBaseURL(r), r.URL.Path, "next")
}

func TestListsPaginate(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		path, item string
		list       func(*oktasdk.APIClient) (int, error)
	}{
		"policies": {"/api/v1/policies", `[{"id":"policy-%d","type":"ACCESS_POLICY","name":"Policy"}]`,
			func(c *oktasdk.APIClient) (int, error) {
				policies, err := getAppSignOnPolicies(ctx, c)
				return len(AppSignOnPolicyGenerator{}.createResources(policies)), err
			}},
		"rules": {"/api/v1/policies/policy-1/rules", `[{"id":"rule-%d","type":"ACCESS_POLICY","name":"Rule"}]`,
			func(c *oktasdk.APIClient) (int, error) {
				rules, err := getAppSignOnPolicyRules(ctx, c, "policy-1")
				return len(AppSignOnPolicyRuleGenerator{}.createResources(rules, "policy-1")), err
			}},
		"scopes": {"/api/v1/authorizationServers/server-1/scopes", `[{"id":"scope-%d","name":"scope"}]`,
			func(c *oktasdk.APIClient) (int, error) {
				scopes, err := getAuthorizationServerScopes(ctx, c, "server-1")
				return len(scopes), err
			}},
		"user types": {"/api/v1/meta/types/user", `[{"id":"type-%d","name":"type"}]`,
			func(c *oktasdk.APIClient) (int, error) {
				types, err := getUserTypes(ctx, c)
				return len(types), err
			}},
	} {
		first, second := fmt.Sprintf(tc.item, 1), fmt.Sprintf(tc.item, 2)
		t.Run(name, func(t *testing.T) {
			got, err := tc.list(newTestOktaClient(t, oktaPages(t, tc.path, first, second, nil)))
			if err != nil || got != 2 {
				t.Errorf("got %d objects, %v; want 2", got, err)
			}
			_, err = tc.list(newTestOktaClient(t, oktaPages(t, tc.path, first, second, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Link", oktaNextLink(r))
				_, _ = strings.NewReader(second).WriteTo(w)
			})))
			if err == nil {
				t.Error("a repeated next link was accepted")
			}
			// The SDK reports no error for this response.
			_, err = tc.list(newTestOktaClient(t, oktaPages(t, tc.path, first, second, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
			})))
			if err == nil || !strings.Contains(err.Error(), "502") {
				t.Errorf("error = %v, want the failure of the second page", err)
			}
		})
	}
}

// The client of the service must wait. Its requests go to a network in memory.
func TestRateLimitedPageIsRepeated(t *testing.T) {
	const always = 100
	for name, tt := range map[string]struct {
		retries  string // of the user
		failures int
		requests int
	}{
		"recovers":          {"", 2, 4},
		"gives up":          {"", always, 5},
		"fewer by the user": {"1", always, 3},
		"none by the user":  {"0", always, 2},
	} {
		t.Run(name, func(t *testing.T) {
			var pages []string
			server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				pages = append(pages, r.URL.Query().Get("after"))
				w.Header().Set("Content-Type", "application/json")
				switch {
				case len(pages) == 1:
					w.Header().Set("Link", fmt.Sprintf("<https://%s%s?after=second>; rel=%q", r.Host, r.URL.Path, "next"))
					_, _ = strings.NewReader(`[{"id":"type-1","name":"one"}]`).WriteTo(w)
				case len(pages) <= 1+tt.failures:
					// The client waits for one second more than the difference.
					now := time.Now().UTC().Truncate(time.Second)
					w.Header().Set("Date", now.Format("Mon, 02 Jan 2006 15:04:05 GMT"))
					w.Header().Set("X-Rate-Limit-Reset", strconv.FormatInt(now.Unix()-1, 10))
					writeOktaError(t, w, http.StatusTooManyRequests, "limited")
				default:
					_, _ = strings.NewReader(`[{"id":"type-2","name":"two"}]`).WriteTo(w)
				}
			}))
			previous := http.DefaultTransport
			defer func() { http.DefaultTransport = previous }()
			http.DefaultTransport = server.Client().Transport
			t.Setenv("OKTA_CLIENT_RATE_LIMIT_MAX_RETRIES", tt.retries)
			if tt.retries == "" {
				os.Unsetenv("OKTA_CLIENT_RATE_LIMIT_MAX_RETRIES")
			}
			var g UserTypeGenerator
			g.SetArgs(map[string]any{"org_name": "example", "base_url": "okta.com", "api_token": "test-token"})
			err := g.InitResources()
			if recovers := tt.failures != always; (err == nil) != recovers || recovers && len(g.Resources) != 2 {
				t.Errorf("found %d types: %v", len(g.Resources), err)
			}
			if err != nil && !new(OktaProvider).Throttled(err) {
				t.Errorf("not reported as throttling: %v", err)
			}
			if len(pages) != tt.requests || slices.Contains(pages[1:], "") {
				t.Errorf("read the pages %q, want %d requests", pages, tt.requests)
			}
		})
	}
	if new(OktaProvider).Throttled(errors.New("the rule allows too many requests")) {
		t.Error("another text counts as throttling")
	}
}

// Both clients wait for the end of the limit, also before a later page.
func TestWaitEndsWithTheCommand(t *testing.T) {
	for _, tt := range []struct {
		service string
		page    int
	}{{"okta_user_type", 1}, {"okta_user_type", 2}, {"okta_factor", 1}} {
		service, page, requests := tt.service, tt.page, 0
		ctx, cancel := context.WithCancel(t.Context())
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Authorization"); got != "SSWS test-token" {
				t.Errorf("%s: page %d with the authorization %q", service, requests+1, got)
			}
			if requests++; requests < page {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Link", fmt.Sprintf("<https://%s%s?after=second>; rel=%q", r.Host, r.URL.Path, "next"))
				_, _ = strings.NewReader(`[{"id":"type-1","name":"one"}]`).WriteTo(w)
				return
			}
			now := time.Now().UTC()
			w.Header().Set("Date", now.Format(http.TimeFormat))
			w.Header().Set("X-Rate-Limit-Reset", strconv.FormatInt(now.Unix()+20, 10))
			writeOktaError(t, w, http.StatusTooManyRequests, "limited")
			time.AfterFunc(50*time.Millisecond, cancel)
		}))
		previous := http.DefaultTransport
		http.DefaultTransport = server.Client().Transport
		p := OktaProvider{orgName: "example", baseURL: "okta.com", apiToken: "test-token"}
		err := p.InitService(service, false)
		if err == nil {
			p.GetService().(interface{ UseContext(context.Context) }).UseContext(ctx)
			start := time.Now()
			err = p.GetService().InitResources()
			if waited := time.Since(start); waited > 10*time.Second {
				t.Errorf("%s stopped after %s on page %d", service, waited, page)
			}
		}
		http.DefaultTransport = previous
		cancel()
		if err == nil || !strings.Contains(err.Error(), "context canceled") { // The v9 client keeps only the text.
			t.Errorf("%s: got %v", service, err)
		}
		if requests != page {
			t.Errorf("%s: sent %d requests, want %d", service, requests, page)
		}
	}
}

func TestPolicyRulesRejectRepeatedPages(t *testing.T) {
	const rule = `[{"id":"rule-1","type":"PASSWORD","name":"Rule"}]`
	server := httptest.NewServer(oktaPages(t, "/api/v1/policies/policy-1/rules", rule, rule, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Link", oktaNextLink(r))
		_, _ = strings.NewReader(rule).WriteTo(w)
	}))
	defer server.Close()
	if _, err := listPolicyRules(t.Context(), newTestOktaSupplement(t, server), "policy-1"); err == nil {
		t.Error("a repeated next link was accepted")
	}
}
