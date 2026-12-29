// SPDX-License-Identifier: Apache-2.0

package heroku

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type recorder struct{ paths []string }

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.paths = append(r.paths, req.URL.Path)
	body := "[]"
	switch req.URL.Path {
	case "/teams/fixture/apps":
		body = `[{"id":"app-1","name":"one"},{"id":"app-2","name":"two"}]`
	case "/apps/app-1":
		body = `{"id":"app-1","name":"one"}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

// Discovery may read an app only by its ID. Another field needs the refreshed
// app, and an ID without a type can belong to one of its resources.
func TestAppFilters(t *testing.T) {
	for _, tc := range []struct {
		team, filter string
		apps         []string
		fails        bool
	}{
		{"", "app=app-1", []string{"app-1"}, false},
		{"", "heroku_app=app-1", []string{"app-1"}, false},
		{"", "Type=heroku_app;Name=id;Value=app-1", []string{"app-1"}, false},
		{"", "Name=id;Value=app-1", []string{"app-1"}, false},
		{"", "Type=heroku_app;Name=region;Value=us", nil, true},
		{"", "Type=app;Name=region;Value=us", nil, true},
		{"", "heroku_domain=domain-1", nil, true},
		{"fixture", "Type=heroku_app;Name=region;Value=us", []string{"app-1", "app-2"}, false},
		{"fixture", "Type=app;Name=region;Value=us", []string{"app-1", "app-2"}, false},
		{"fixture", "Name=region", []string{"app-1", "app-2"}, false},
		{"fixture", "Name=id;Value=domain-1", []string{"app-1", "app-2"}, false},
		{"fixture", "heroku_domain=domain-1", []string{"app-1", "app-2"}, false},
	} {
		t.Run(tc.team+" "+tc.filter, func(t *testing.T) {
			requests := &recorder{}
			defer func(old http.RoundTripper) { http.DefaultTransport = old }(http.DefaultTransport)
			http.DefaultTransport = requests
			g := &AppGenerator{}
			g.SetProviderName("heroku")
			g.SetArgs(map[string]any{"api_key": "key", "team": tc.team})
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); (err != nil) != tc.fails {
				t.Errorf("error = %v, want one %t", err, tc.fails)
			}
			var apps []string
			for _, r := range g.Resources {
				if r.InstanceInfo.Type == "heroku_app" {
					apps = append(apps, r.InstanceState.ID)
				}
			}
			if !slices.Equal(apps, tc.apps) || slices.Contains(requests.paths, "/apps/us") || slices.Contains(requests.paths, "/apps/domain-1") {
				t.Errorf("apps = %v, want %v; requests: %v", apps, tc.apps, requests.paths)
			}
		})
	}
}
