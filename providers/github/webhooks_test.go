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

	githubAPI "github.com/google/go-github/v93/github"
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
