// SPDX-License-Identifier: Apache-2.0

package github

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	githubAPI "github.com/google/go-github/v93/github"
)

func TestGitHubScopeChecksOnlySelectedOwners(t *testing.T) {
	for _, key := range []string{"repositories", "user_ssh_keys"} {
		t.Run(key, func(t *testing.T) {
			path, kind := "/tenant/api/v3/orgs/demo", "Organization"
			if key == "user_ssh_keys" {
				path, kind = "/tenant/api/v3/user", "User"
			}
			id := 42
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != path {
					unexpectedGitHubRequest(t, w, r)
					return
				}
				_, _ = fmt.Fprintf(w, `{"type":%q,"login":"Demo","id":%d}`, kind, id)
			}))
			defer server.Close()
			p := &GithubProvider{owner: "demo", token: "fixture", baseURL: server.URL + "/tenant/api/v3/"}
			if err := p.PrepareImport(t.Context(), []string{key}); err != nil {
				t.Fatal(err)
			}
			before, err := p.VerifiedImportScope(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			id++
			if _, err := p.VerifiedImportScope(t.Context()); err == nil {
				t.Fatal("accepted identity change during discovery")
			}
			if err := p.PrepareImport(t.Context(), []string{key}); err != nil {
				t.Fatal(err)
			}
			after, err := p.VerifiedImportScope(t.Context())
			if err != nil || before == after {
				t.Fatalf("reassigned ID did not change scope: %v", err)
			}
		})
	}
}

func TestGitHubTypedTeamChildOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/api/v3/organizations/111/team/222":
			_, _ = fmt.Fprint(w, `{"id":222,"name":"Core","slug":"core","organization":{"login":"demo","id":111}}`)
		case "/api/v3/orgs/demo/teams/core/repos?per_page=100":
			_, _ = fmt.Fprint(w, `[{"name":"keep","full_name":"demo/keep"},{"name":"skip","full_name":"demo/skip"}]`)
		default:
			unexpectedGitHubRequest(t, w, r)
		}
	}))
	defer server.Close()
	g := TeamsGenerator{}
	g.SetArgs(map[string]any{"owner": "demo", "org_id": int64(111), "base_url": server.URL, "app_id": int64(0), "token": "fixture"})
	if err := g.ParseFilters([]string{"github_team_repository='222:keep'"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	assertGithubResources(t, g.Resources, []githubResourceWant{{id: "222:keep", name: "tfer--Core_keep", typ: "github_team_repository"}})
}

func TestGitHubGlobalFilterKeepsMatchingTeamSiblings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/api/v3/orgs/demo/teams?per_page=100":
			_, _ = fmt.Fprint(w, `[{"id":222,"name":"Core","slug":"core"}]`)
		case "/api/v3/orgs/demo/teams/core/repos?per_page=100":
			_, _ = fmt.Fprint(w, `[{"name":"api","full_name":"demo/api"}]`)
		case "/api/graphql":
			writeTeamMembers(t, w, r, 222, map[string]string{"": "alice", "next": "bob"})
		default:
			unexpectedGitHubRequest(t, w, r)
		}
	}))
	defer server.Close()
	g := TeamsGenerator{}
	g.SetArgs(map[string]any{"owner": "demo", "org_id": int64(111), "base_url": server.URL, "app_id": int64(0), "token": "fixture"})
	if err := g.ParseFilters([]string{"team_membership='222:alice'", "Name=team_id;Value=222"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "github_team" {
			r.InstanceState.Attributes["team_id"] = "222"
		}
	}
	g.PostRefreshCleanup()
	assertGithubResources(t, g.Resources, []githubResourceWant{
		{id: "222:alice", name: "tfer--Core_alice", typ: "github_team_membership"},
		{id: "222:api", name: "tfer--Core_api", typ: "github_team_repository"},
	})
}

func TestGitHubFiltersSkipOwnersWithoutTheParent(t *testing.T) {
	for _, tc := range []struct {
		status  int
		wantErr bool
	}{{http.StatusNotFound, false}, {http.StatusForbidden, true}} {
		for _, filter := range []string{"repository=repo-one", "repository_collaborator='repo-one:alice'", "team=222", "team_membership='222:alice'"} {
			t.Run(fmt.Sprintf("%d_%s", tc.status, filter), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.RequestURI() {
					case "/api/v3/repos/demo/repo-one", "/api/v3/organizations/111/team/222":
						http.Error(w, `{"message":"fixture"}`, tc.status)
					default:
						unexpectedGitHubRequest(t, w, r)
					}
				}))
				defer server.Close()
				var g terraformutils.ServiceGenerator = &RepositoriesGenerator{}
				if strings.HasPrefix(filter, "team") {
					g = &TeamsGenerator{}
				}
				g.SetArgs(map[string]any{"owner": "demo", "org_id": int64(111), "base_url": server.URL, "app_id": int64(0), "token": "fixture"})
				if err := g.ParseFilters([]string{filter}); err != nil {
					t.Fatal(err)
				}
				if err := g.InitResources(); (err != nil) != tc.wantErr || len(g.GetResources()) != 0 {
					t.Fatalf("got %d resources and error %v", len(g.GetResources()), err)
				}
			})
		}
	}
}

func TestGitHubEmptyRulesNeedNoRepositoryRoleForApps(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"data":{"repository":{"id":"repo","nameWithOwner":"org/demo","viewerCanAdminister":false,"branchProtectionRules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}}`)
	}))
	defer server.Close()
	g := RepositoriesGenerator{}
	g.SetArgs(map[string]any{"owner": "org", "token": "ghs_fixture"})
	repo := &githubAPI.Repository{Name: new("demo"), NodeID: new("repo"), FullName: new("org/demo")}
	rules, err := g.createRepositoryBranchProtectionResources(t.Context(), newTestGitHubClient(t, server), repo)
	if err != nil || len(rules) != 0 {
		t.Fatalf("got %d rules and error %v", len(rules), err)
	}
}

func TestGitHubRejectsUnverifiedRules(t *testing.T) {
	for _, tc := range []struct {
		name, fullName, payload string
		wantCalls               int
	}{
		{"wrong owner", "other/demo", "", 0},
		{"partial data", "org/demo", `{"errors":[{"message":"not for logs"}],"data":{"repository":{"id":"repo","nameWithOwner":"org/demo","branchProtectionRules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}}`, 1},
		{"wrong repository", "org/demo", `{"data":{"repository":{"id":"other","nameWithOwner":"org/demo","branchProtectionRules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}}`, 1},
		{"invisible rules", "org/demo", `{"data":{"repository":{"id":"repo","nameWithOwner":"org/demo","viewerCanAdminister":false,"branchProtectionRules":{"nodes":[],"pageInfo":{"hasNextPage":false}}}}}`, 1},
		{"repeated cursor", "org/demo", `{"data":{"repository":{"id":"repo","nameWithOwner":"org/demo","branchProtectionRules":{"nodes":[],"pageInfo":{"hasNextPage":true,"endCursor":"again"}}}}}`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET /tenant/api/v3/repos/org/demo":
					_, _ = fmt.Fprintf(w, `{"name":"demo","node_id":"repo","full_name":%q}`, tc.fullName)
				case "POST /tenant/api/graphql":
					calls++
					if calls > tc.wantCalls {
						unexpectedGitHubRequest(t, w, r)
						return
					}
					_, _ = fmt.Fprint(w, tc.payload)
				default:
					unexpectedGitHubRequest(t, w, r)
				}
			}))
			defer server.Close()
			g := RepositoriesGenerator{}
			g.SetArgs(map[string]any{"owner": "org", "base_url": server.URL + "/tenant", "app_id": int64(0), "token": "fixture"})
			if err := g.ParseFilters([]string{"branch_protection='demo:main'"}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err == nil || strings.Contains(err.Error(), "not for logs") || calls != tc.wantCalls {
				t.Fatalf("got %d rule reads and error %v", calls, err)
			}
		})
	}
}
