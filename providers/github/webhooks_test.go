// SPDX-License-Identifier: Apache-2.0

package github

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	githubAPI "github.com/google/go-github/v94/github"
)

func TestWebhooksWithCredentialsAreSkipped(t *testing.T) {
	const hooks = `[
		{"id":1,"config":{"url":"https://ci.example.test/github-webhook/"}},
		{"id":2,"config":{"url":"https://ci.example.test/hook","secret":"********"}},
		{"id":3,"config":{"url":"https://ci.example.test/hook?token=marker"}}
	]`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/orgs/demo/hooks", "/repos/demo/api/hooks":
			_, _ = fmt.Fprint(w, hooks)
		default:
			unexpectedGitHubRequest(t, w, r)
		}
	}))
	defer server.Close()
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)

	org := OrganizationWebhooksGenerator{}
	org.SetArgs(map[string]any{"owner": "demo", "base_url": server.URL, "app_id": int64(0), "token": "fixture"})
	if err := org.InitResources(); err != nil {
		t.Fatal(err)
	}
	assertGithubResources(t, org.Resources, []githubResourceWant{{id: "1", name: "tfer--1", typ: "github_organization_webhook"}})

	g := RepositoriesGenerator{}
	g.SetArgs(map[string]any{"owner": "demo"})
	rows, err := g.createRepositoryWebhookResources(t.Context(), newTestGitHubClient(t, server), &githubAPI.Repository{Name: new("api")})
	if err != nil {
		t.Fatal(err)
	}
	assertGithubResources(t, rows, []githubResourceWant{{id: "1", name: "tfer--api_1", typ: "github_repository_webhook"}})

	for _, want := range []string{"organization webhook 2", "organization webhook 3", "api webhook 2", "api webhook 3"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log does not mention %s", want)
		}
	}
	if strings.Contains(logs.String(), "marker") || strings.Contains(logs.String(), "ci.example.test") {
		t.Error("log contains a delivery URL")
	}
}

// A filter for the other webhooks is how a strict import passes.
func TestWebhookSkipsFollowIDFilters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `[{"id":1,"config":{"url":"https://ci.example.test/x"}},{"id":2,"config":{"url":"https://ci.example.test/x","secret":"********"}}]`)
	}))
	defer server.Close()
	for id, want := range map[string]int{"": 1, "1": 0, "2": 1} {
		org, repo := &OrganizationWebhooksGenerator{}, &RepositoriesGenerator{}
		for kind, g := range map[string]terraformutils.ServiceGenerator{"organization_webhook": org, "repository_webhook": repo} {
			g.SetProviderName("github")
			g.SetArgs(map[string]any{"owner": "demo", "base_url": server.URL, "app_id": int64(0), "token": "fixture"})
			if id != "" {
				if err := g.ParseFilters([]string{kind + "=" + id}); err != nil {
					t.Fatal(err)
				}
			}
			skips := &importreport.Skips{}
			g.CollectSkips(skips)
			var err error
			if kind == "organization_webhook" {
				err = org.InitResources()
			} else {
				_, err = repo.createRepositoryWebhookResources(t.Context(), newTestGitHubClient(t, server), &githubAPI.Repository{Name: new("api")})
			}
			if err != nil {
				t.Fatal(err)
			}
			rows := skips.All()
			if len(rows) != want || want != 0 && (rows[0].Type != "github_"+kind || rows[0].Requested != (id == "2")) {
				t.Errorf("%s=%s: counted %v, want %d", kind, id, rows, want)
			}
		}
	}
}

func TestCredentialURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://ci.example.test/github-webhook/":                                        false,
		"https://api.example.test:8443/v2/teams/platform-engineering/GitHubEventHandler": false,
		"https://user:pass@ci.example.test/hook":                                         true,
		"https://token@ci.example.test/hook":                                             true,
		"https://ci.example.test/hook?code=x":                                            true,
		"https://hooks.slack.com/services/T0/B0/x":                                       true,
		"https://hooks.zapier.com/hooks/catch/1/x":                                       true,
		"https://team.webhook.office.com/webhookb2/x":                                    true,
		"https://ci.example.test/hook/4f9c2d7ab81e4c06":                                  true,
		"https://ci.example.test/0f8fad5b-d9cb-469f-a165-70867728950e":                   true,
		"https://ci.example.test/%zz":                                                    true,
	} {
		if got := credentialURL(raw); got != want {
			t.Errorf("credentialURL(%q) = %t, want %t", raw, got, want)
		}
	}
}

func TestWebhookPlansCannotPublishCredentials(t *testing.T) {
	const safe = "https://ci.example.test/hook"
	for _, kind := range []string{"github_repository_webhook", "github_organization_webhook"} {
		for _, tc := range []struct {
			name, stateSecret, typedSecret, itemSecret, url string
			wantErr                                         bool
		}{
			{name: "no secret", url: safe},
			{name: "masked state", stateSecret: "********", url: safe, wantErr: true},
			{name: "masked typed state", typedSecret: "********", url: safe, wantErr: true},
			{name: "masked configuration", itemSecret: "********", url: safe, wantErr: true},
			{name: "URL credential", url: safe + "?token=marker", wantErr: true},
		} {
			t.Run(kind+" "+tc.name, func(t *testing.T) {
				r := terraformutils.Resource{
					InstanceInfo: &tfcompat.InstanceInfo{Type: kind},
					InstanceState: &tfcompat.InstanceState{
						ID:              "1",
						Attributes:      map[string]string{"configuration.0.url": tc.url, "configuration.0.secret": tc.stateSecret},
						TypedAttributes: []byte(fmt.Sprintf(`{"configuration":[{"url":%q,"secret":%q}]}`, tc.url, tc.typedSecret)),
					},
					Item: map[string]any{"configuration": []any{map[string]any{"url": tc.url, "secret": tc.itemSecret}}},
				}
				err := (&GithubProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"hooks": {r}})
				if (err != nil) != tc.wantErr || (err != nil && strings.Contains(err.Error(), "marker")) {
					t.Fatalf("got error %v", err)
				}
			})
		}
	}
}
