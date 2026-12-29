// SPDX-License-Identifier: Apache-2.0

package heroku

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// recorder answers for two apps of a team, each with an add-on, a domain and a
// drain. Heroku manages the certificate of the second app, which only the
// details of the app say. Nobody may read its certificates or drains.
type recorder struct{ paths []string }

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	r.paths = append(r.paths, strings.TrimPrefix(path, "/"))
	body, status := "[]", http.StatusOK
	list, app := "", ""
	if parts := strings.Split(path, "/"); len(parts) == 4 && parts[1] == "apps" {
		app, list = strings.TrimPrefix(parts[2], "app-"), parts[3]
	}
	switch {
	case path == "/teams/fixture/apps":
		body = `[{"id":"app-1","name":"one"},{"id":"app-2","name":"two"}]`
	case path == "/apps/app-1", path == "/apps/one":
		body = `{"id":"app-1","name":"one"}`
	case path == "/apps/app-2":
		body = `{"id":"app-2","name":"two","acm":true}`
	case path == "/apps/app-9":
		body = `{"id":"app-9","name":"nine","team":{"id":"team-9","name":"other"}}`
	case strings.HasPrefix(path, "/teams/"):
		status = http.StatusNotFound
	case list == "addons":
		body = fmt.Sprintf(`[{"id":"addon-%s","name":"db-%[1]s"}]`, app)
	case strings.HasSuffix(path, "/addon-attachments"):
		addon := strings.TrimPrefix(strings.Split(path, "/")[2], "addon-")
		body = fmt.Sprintf(`[{"id":"attachment-%s","name":"DB","app":{"id":"app-%[1]s"},"addon":{"id":"addon-%[1]s"}}]`, addon)
	case list == "domains":
		body = fmt.Sprintf(`[{"id":"domain-%s","hostname":"www.example.com"}]`, app)
	case (list == "log-drains" || list == "sni-endpoints") && app == "2":
		status = http.StatusForbidden
	case list == "sni-endpoints":
		body = fmt.Sprintf(`[{"id":"ssl-%s","name":"cert","domains":["domain-%[1]s"]}]`, app)
	case list == "log-drains":
		body = `[{"id":"d"}]`
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

// Without a team, discovery may ask for an app only by its ID or name. With one,
// only the list of the team says which apps there are. Another field needs the
// refreshed app, and an ID without a type can belong to one of its resources.
func TestAppFilters(t *testing.T) {
	const all1 = "addon=addon-1 addon_attachment=attachment-1 app=app-1 domain=domain-1 drain=app-1:d ssl=ssl-1"
	const team = "teams/fixture/apps"
	const one = team + " apps/app-1"
	for _, tc := range []struct {
		team, filters string
		found         string // empty if the import must fail, "-" for nothing
		reads         string // of the apps, and of the lists below app-2
	}{
		{"", "app=app-1", all1, "apps/app-1"},
		{"", "heroku_app=app-1", all1, "apps/app-1"},
		{"", "heroku_app=one", all1, "apps/one"},
		{"", "Type=heroku_app;Name=id;Value=app-1", all1, "apps/app-1"},
		{"", "Name=id;Value=app-1", "app=app-1", "apps/app-1"},
		{"", "app=app-1 heroku_domain=domain-2", strings.Replace(all1, " domain=domain-1", "", 1), "apps/app-1"},
		{"", "Type=heroku_app;Name=region;Value=us", "", ""},
		{"", "Type=app;Name=region;Value=us", "", ""},
		{"", "heroku_domain=domain-1", "", ""},
		{"", "", "", ""},
		{"fixture", "heroku_app=app-1", all1, one},
		{"fixture", "app=one", all1, one},
		{"fixture", "app=app-1:app-9 app=one", all1, one},
		{"fixture", "app=app-9", "-", team}, // an app of another team
		{"fixture", "app=nine", "-", team},
		{"missing", "app=app-1", "", "teams/missing/apps"},
		{"fixture", "app=app-1 domain=domain-2", "addon=addon-1 addon_attachment=attachment-1 app=app-1 domain=domain-2 drain=app-1:d ssl=ssl-1",
			one + " apps/app-2" + " apps/app-2/domains"},
		{"fixture", "app=app-1 addon=addon-2", "addon=addon-2 addon_attachment=attachment-2 app=app-1 domain=domain-1 drain=app-1:d ssl=ssl-1",
			one + " apps/app-2" + " apps/app-2/addons"},
		{"fixture", "app=app-1 drain='app-1:d'", all1, one},
		{"fixture", "Type=heroku_app;Name=region;Value=us drain='app-1:d'", "addon=addon-1 addon=addon-2 addon_attachment=attachment-1 addon_attachment=attachment-2 app=app-1 app=app-2 domain=domain-1 domain=domain-2 drain=app-1:d ssl=ssl-1",
			one + " apps/app-2" + " apps/app-2/features apps/app-2/addons apps/app-2/webhooks apps/app-2/domains apps/app-2/formation"},
		{"fixture", "Name=id;Value=domain-2 drain=none addon=none", "domain=domain-2",
			one + " apps/app-2 apps/app-2/addons apps/app-2/webhooks apps/app-2/domains apps/app-2/formation"},
		{"fixture", "app=two drain=none", "addon=addon-2 addon_attachment=attachment-2 app=app-2 domain=domain-2",
			team + " apps/app-2 apps/app-2/features apps/app-2/addons apps/app-2/webhooks apps/app-2/domains apps/app-2/formation"},
		{"", "app=app-2 drain=none", "addon=addon-2 addon_attachment=attachment-2 app=app-2 domain=domain-2",
			"apps/app-2 apps/app-2/features apps/app-2/addons apps/app-2/webhooks apps/app-2/domains apps/app-2/formation"},
	} {
		t.Run(tc.team+" "+tc.filters, func(t *testing.T) {
			requests := &recorder{}
			defer func(old http.RoundTripper) { http.DefaultTransport = old }(http.DefaultTransport)
			http.DefaultTransport = requests
			g := &AppGenerator{}
			g.SetProviderName("heroku")
			g.SetArgs(map[string]any{"api_key": "key", "team": tc.team})
			if err := g.ParseFilters(strings.Fields(tc.filters)); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); (err != nil) != (tc.found == "") {
				t.Errorf("error = %v", err)
			}
			var found, reads []string
			for _, r := range g.Resources {
				found = append(found, strings.TrimPrefix(r.InstanceInfo.Type, "heroku_")+"="+r.InstanceState.ID)
			}
			slices.Sort(found)
			for _, path := range requests.paths {
				if strings.Count(path, "/") == 1 || strings.HasPrefix(path, "teams/") || strings.HasPrefix(path, "apps/app-2/") {
					reads = append(reads, path)
				}
			}
			if got := strings.Join(found, " "); got != strings.Trim(tc.found, "-") {
				t.Errorf("found %s\nwant  %s", got, tc.found)
			}
			if got := strings.Join(reads, " "); got != tc.reads {
				t.Errorf("read %s\nwant %s", got, tc.reads)
			}
		})
	}
}
