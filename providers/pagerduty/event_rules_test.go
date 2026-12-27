// SPDX-License-Identifier: Apache-2.0

package pagerduty

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type pagerDutyResponder func(*http.Request) (int, string)

func (f pagerDutyResponder) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := f(r)
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(body)), Request: r,
	}, nil
}

func TestEventRulesPaginate(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, tc := range []struct{ service, parents, rules, kind string }{
		{"service", `{"services":[{"id":"P1","name":"api"}],"more":false,"limit":25,"offset":0}`, "/services/P1/rules", "pagerduty_service_event_rule"},
		{"ruleset", `{"rulesets":[{"id":"P1","name":"api"}],"more":false,"limit":25,"offset":0}`, "/rulesets/P1/rules", "pagerduty_ruleset_rule"},
	} {
		for name, page := range map[string]struct {
			status int
			body   string
			want   string
		}{
			"last page": {http.StatusOK, `{"rules":[{"id":"rule-2"}],"limit":25,"offset":25,"more":false}`, "rule-1 rule-2"},
			"repeated":  {http.StatusOK, `{"rules":[{"id":"rule-1"}],"limit":25,"offset":0,"more":true}`, ""},
			"denied":    {http.StatusForbidden, `{"error":{"code":2010,"message":"Access Denied"}}`, ""},
		} {
			t.Run(tc.service+"/"+name, func(t *testing.T) {
				calls := 0
				http.DefaultTransport = pagerDutyResponder(func(r *http.Request) (int, string) {
					if r.Header.Get("Authorization") != "Token token=test-token" {
						t.Error("a page was requested without credentials")
					}
					if calls++; calls > 6 {
						t.Error("kept requesting a repeated page")
						return http.StatusForbidden, `{}`
					}
					switch {
					case r.URL.Path != tc.rules:
						return http.StatusOK, tc.parents
					case r.URL.Query().Get("offset") == "25":
						return page.status, page.body
					default:
						return http.StatusOK, `{"rules":[{"id":"rule-1"}],"limit":25,"offset":0,"more":true}`
					}
				})
				p := &PagerDutyProvider{token: "test-token"}
				if err := p.InitService(tc.service, false); err != nil {
					t.Fatal(err)
				}
				err := p.Service.InitResources()
				if page.want == "" {
					if err == nil {
						t.Fatal("an incomplete list was accepted")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var ids []string
				for _, r := range p.Service.GetResources() {
					if r.InstanceInfo.Type == tc.kind {
						ids = append(ids, r.InstanceState.ID)
					}
				}
				if got := strings.Join(ids, " "); got != page.want {
					t.Fatalf("rules = %q, want %q", got, page.want)
				}
			})
		}
	}
}
