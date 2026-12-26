// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
