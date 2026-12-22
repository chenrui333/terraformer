// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	githubAPI "github.com/google/go-github/v93/github"
)

// writeTeamMembers mimics GraphQL. Without membership:IMMEDIATE it also lists
// child-team members, like the REST endpoint does.
func writeTeamMembers(t *testing.T, w http.ResponseWriter, r *http.Request, id int, pages map[string]string) {
	t.Helper()
	var req struct {
		Query     string
		Variables struct{ Owner, Slug, Cursor string }
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Error(err)
		return
	}
	login, ok := pages[req.Variables.Cursor]
	if !ok || r.Method != http.MethodPost {
		unexpectedGitHubRequest(t, w, r)
		return
	}
	nodes := fmt.Sprintf(`{"login":%q}`, login)
	if !strings.Contains(req.Query, "membership:IMMEDIATE") {
		nodes += `,{"login":"child-member"}`
	}
	next := `"hasNextPage":false`
	if _, more := pages["next"]; more && req.Variables.Cursor == "" {
		next = `"hasNextPage":true,"endCursor":"next"`
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"data":{"organization":{"team":{"databaseId":%d,"members":{"nodes":[%s],"pageInfo":{%s}}}}}}`, id, nodes, next)
}

func TestTeamsInitResourcesPagination(t *testing.T) {
	const path = "/api/v3/orgs/test-org/teams"
	var teams []string
	var want []githubResourceWant
	for i := 1; i <= 101; i++ {
		id := strconv.Itoa(i)
		teams = append(teams, fmt.Sprintf(`{"id":%d,"name":"team%d","slug":"team%d"}`, i, i, i))
		want = append(want,
			githubResourceWant{id: id, name: "tfer--team" + id, typ: "github_team"},
			githubResourceWant{id: id + ":alice", name: "tfer--team" + id + "_alice", typ: "github_team_membership"},
			githubResourceWant{id: id + ":api", name: "tfer--team" + id + "_api", typ: "github_team_repository"},
		)
	}

	for _, tc := range []struct {
		name         string
		failPageTwo  bool
		wantChildren int
	}{
		{name: "all teams", wantChildren: 101},
		{name: "second page denied", failPageTwo: true, wantChildren: 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var parents, members, repos int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/graphql" {
					members++
					writeTeamMembers(t, w, r, members, map[string]string{"": "alice"})
					return
				}
				page, ok := githubTestPage(t, r)
				if !ok {
					http.Error(w, "unexpected pagination query", http.StatusBadRequest)
					return
				}
				switch r.URL.Path {
				case path:
					parents++
					switch {
					case parents == 1 && page == 1:
						writeGitHubTestPage(w, r, "http://"+r.Host, 2, "["+strings.Join(teams[:100], ",")+"]")
					case parents == 2 && page == 2:
						if tc.failPageTwo {
							http.Error(w, `{"message":"teams denied"}`, http.StatusForbidden)
							return
						}
						writeGitHubTestPage(w, r, "", 0, "["+teams[100]+"]")
					default:
						unexpectedGitHubPage(t, w, r, page)
					}
				case fmt.Sprintf("%s/team%d/repos", path, repos+1):
					repos++
					writeGitHubTestPage(w, r, "", 0, `[{"name":"api","full_name":"test-org/api"}]`)
				default:
					unexpectedGitHubRequest(t, w, r)
				}
			}))
			g := TeamsGenerator{}
			g.SetArgs(map[string]interface{}{
				"owner": "test-org", "base_url": server.URL, "app_id": int64(0), "token": "test-token",
			})
			err := g.InitResources()
			server.Close()
			switch {
			case tc.failPageTwo:
				if err == nil || !strings.Contains(err.Error(), "list github teams for test-org") || !strings.Contains(err.Error(), "teams denied") {
					t.Fatalf("expected second page permission error with organization context, got %v", err)
				}
			case err != nil:
				t.Fatal(err)
			default:
				assertGithubResources(t, g.Resources, want)
			}
			if parents != 2 || members != tc.wantChildren || repos != tc.wantChildren {
				t.Fatalf("requests (teams, members, repos) = (%d, %d, %d), want (2, %d, %d)", parents, members, repos, tc.wantChildren, tc.wantChildren)
			}
		})
	}
}

func TestTeamChildResourcesPaginateAndMap(t *testing.T) {
	ctx := context.Background()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/graphql" {
			writeTeamMembers(t, w, r, 42, map[string]string{"": "alice", "next": "bob"})
			return
		}
		page, ok := githubTestPage(t, r)
		if !ok {
			http.Error(w, "unexpected pagination query", http.StatusBadRequest)
			return
		}

		switch r.URL.Path {
		case "/orgs/test-org/teams/platform/repos":
			switch page {
			case 1:
				writeGitHubTestPage(w, r, server.URL, 2, `[{"name":"api","full_name":"test-org/api"},{"name":"worker","full_name":"other/worker"}]`)
			case 2:
				writeGitHubTestPage(w, r, server.URL, 0, `[{"name":"worker","full_name":"TEST-ORG/worker"}]`)
			default:
				unexpectedGitHubPage(t, w, r, page)
			}
		default:
			unexpectedGitHubRequest(t, w, r)
		}
	}))
	t.Cleanup(server.Close)

	client := newTestGitHubClient(t, server)
	g := TeamsGenerator{}
	g.SetArgs(map[string]interface{}{"owner": "test-org"})
	teamID := int64(42)
	teamName := "Platform"
	teamSlug := "platform"
	team := &githubAPI.Team{
		ID:   &teamID,
		Name: &teamName,
		Slug: &teamSlug,
	}

	members, err := g.createTeamMembersResources(ctx, team, client)
	if err != nil {
		t.Fatalf("createTeamMembersResources returned error: %v", err)
	}
	assertGithubResources(t, members, []githubResourceWant{
		{id: "42:alice", name: "tfer--Platform_alice", typ: "github_team_membership"},
		{id: "42:bob", name: "tfer--Platform_bob", typ: "github_team_membership"},
	})

	repos, err := g.createTeamRepositoriesResources(ctx, team, client)
	if err != nil {
		t.Fatalf("createTeamRepositoriesResources returned error: %v", err)
	}
	assertGithubResources(t, repos, []githubResourceWant{
		{id: "42:api", name: "tfer--Platform_api", typ: "github_team_repository"},
		{id: "42:worker", name: "tfer--Platform_worker", typ: "github_team_repository"},
	})
}
