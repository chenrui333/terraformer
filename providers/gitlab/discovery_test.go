// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func TestGitLabDiscoveryExcludesVariablesAndSharedResources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/api/v4/groups/team":
			fmt.Fprint(w, `{"id":42,"full_path":"team"}`)
		case "/api/v4/groups/42/members":
			fmt.Fprint(w, `[{"id":17,"username":"alex"}]`)
		case "/api/v4/groups/team/projects":
			if req.URL.Query().Get("with_shared") != "false" {
				t.Error("shared projects were not excluded")
			}
			fmt.Fprint(w, `[{"id":91,"path_with_namespace":"team/app"}]`)
		case "/api/v4/projects/91/members":
			fmt.Fprint(w, `[{"id":17,"username":"alex"}]`)
		case "/api/v4/projects/91/protected_branches":
			if req.URL.Query().Get("page") == "2" {
				fmt.Fprint(w, `[{"name":"release-002F-next"}]`)
				return
			}
			w.Header().Set("X-Next-Page", "2")
			fmt.Fprint(w, `[{"name":"main","inherited":true},{"name":"release/next"}]`)
		case "/api/v4/projects/91/protected_tags":
			fmt.Fprint(w, `[{"name":"v*"}]`)
		default:
			t.Errorf("unexpected API request: %s", req.URL.Path)
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	client, err := gitlab.NewClient("test", gitlab.WithBaseURL(server.URL), gitlab.WithHTTPClient(server.Client()), gitlab.WithoutRetries())
	if err != nil {
		t.Fatal(err)
	}
	groups, err := createGroups(t.Context(), client, "team")
	if err != nil {
		t.Fatal(err)
	}
	projects, err := createProjects(t.Context(), client, "team", false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"gitlab_group=42", "gitlab_group_membership=42:17", "gitlab_project=91",
		"gitlab_branch_protection=91:release/next", "gitlab_branch_protection=91:release-002F-next",
		"gitlab_tag_protection=91:v*", "gitlab_project_membership=91:17",
	}
	var got []string
	seen := map[string]bool{}
	for _, r := range append(groups, projects...) {
		if seen[r.InstanceInfo.Id] {
			t.Errorf("duplicate Terraform address %s", r.InstanceInfo.Id)
		}
		seen[r.InstanceInfo.Id] = true
		got = append(got, r.InstanceInfo.Type+"="+r.InstanceState.ID)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("discovered %v; want %v", got, want)
	}
}

// Subgroups are imported on request. Otherwise the import says that it leaves
// them out, unless the user chose that.
func TestGitLabSubgroups(t *testing.T) {
	serve := func(t *testing.T, refused bool) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			query := req.URL.Query()
			switch path := strings.TrimPrefix(req.URL.Path, "/api/v4"); path {
			case "/groups/team":
				fmt.Fprint(w, `{"id":42,"full_path":"team"}`)
			case "/groups/team/descendant_groups":
				if query.Get("all_available") != "true" {
					t.Error("subgroups without a membership were excluded")
				}
				switch {
				case refused:
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprint(w, `{"message":"403 Forbidden"}`)
				case query.Get("page") == "2":
					fmt.Fprint(w, `[{"id":44,"full_path":"team/a/b"}]`)
				default:
					w.Header().Set("X-Next-Page", "2")
					fmt.Fprint(w, `[{"id":43,"full_path":"team/a"},{"id":45,"full_path":"team/a__b"}]`)
				}
			case "/groups/team/projects":
				if query.Get("include_subgroups") == "true" {
					fmt.Fprint(w, `[{"id":91,"path_with_namespace":"team/app"},{"id":92,"path_with_namespace":"team/a/app"},{"id":93,"path_with_namespace":"team/a__app"}]`)
					return
				}
				fmt.Fprint(w, `[{"id":91,"path_with_namespace":"team/app"}]`)
			case "/groups/42/members", "/groups/43/members", "/groups/44/members", "/groups/45/members":
				fmt.Fprint(w, `[{"id":17,"username":"alex"}]`)
			default:
				if !strings.HasPrefix(path, "/projects/") {
					t.Errorf("unexpected API request: %s", path)
				}
				fmt.Fprint(w, `[]`)
			}
		}))
		t.Cleanup(server.Close)
		return server
	}
	all := []string{"42", "42:17", "43", "43:17", "44", "44:17", "45", "45:17"}
	for _, tc := range []struct {
		name, service, choice, filter string
		refused, fails                bool
		want                          []string
		skips                         []importreport.Skip
	}{
		{name: "groups", service: "groups", want: all[:2], skips: []importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "gitlab_group", Objects: 3}}},
		{name: "one requested", service: "groups", filter: "group=44", want: all[:2], skips: []importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "gitlab_group", Objects: 1, Requested: true}}},
		{name: "all groups", service: "groups", choice: "true", want: all},
		{name: "one group", service: "groups", choice: "false", want: all[:2]},
		{name: "refused", service: "groups", refused: true, want: all[:2], skips: []importreport.Skip{{Reason: importreport.ReasonPermission, Type: "gitlab_group", Lists: 1}}},
		{name: "refused but needed", service: "groups", choice: "true", refused: true, fails: true},
		{name: "projects", service: "projects", want: []string{"91"}, skips: []importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "gitlab_project", Unselected: 3}}},
		{name: "one project", service: "projects", filter: "project=91", want: []string{"91"}},
		{name: "a project below", service: "projects", filter: "project=91:92", want: []string{"91"}, skips: []importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "gitlab_project", Unselected: 3}}},
		{name: "all projects", service: "projects", choice: "true", want: []string{"91", "92", "93"}},
		{name: "projects of one group", service: "projects", choice: "false", want: []string{"91"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &GitLabProvider{}
			if err := provider.Init([]string{"team", "fixture", serve(t, tc.refused).URL, tc.choice}); err != nil {
				t.Fatal(err)
			}
			if err := provider.InitService(tc.service, false); err != nil {
				t.Fatal(err)
			}
			if tc.filter != "" {
				if err := provider.Service.ParseFilters([]string{tc.filter}); err != nil {
					t.Fatal(err)
				}
			}
			skips := &importreport.Skips{}
			provider.Service.CollectSkips(skips)
			if err := provider.Service.InitResources(); (err != nil) != tc.fails {
				t.Fatalf("got error %v", err)
			}
			var got []string
			addresses := map[string]bool{}
			for _, r := range provider.Service.GetResources() {
				got = append(got, r.InstanceState.ID)
				addresses[r.InstanceInfo.Id] = true
			}
			if tc.fails {
				return
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) || len(addresses) != len(got) {
				t.Errorf("got %v at %d addresses, want %v", got, len(addresses), tc.want)
			}
			if found := skips.All(); !slices.Equal(found, tc.skips) {
				t.Errorf("counted %v, want %v", found, tc.skips)
			}
		})
	}
	if err := (&GitLabProvider{}).Init([]string{"team", "fixture", "", "yes"}); err == nil {
		t.Error("accepted an unknown choice")
	}
}

// GitLab returns 20 objects in a page unless a request asks for more, up to 100.
func TestGitLabListsUseFullPages(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		size, page := 20, 1
		if n, err := strconv.Atoi(r.URL.Query().Get("per_page")); err == nil {
			size = n
		}
		if n, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil {
			page = n
		}
		items := []map[string]any{}
		for i := (page - 1) * size; i < min(page*size, 100); i++ {
			items = append(items, map[string]any{"id": i + 1, "name": fmt.Sprint(i), "username": fmt.Sprint(i)})
		}
		if page*size < 100 {
			w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(items)
	}))
	defer server.Close()
	client, err := gitlab.NewClient("token", gitlab.WithBaseURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	project, group := &gitlab.Project{ID: 1, PathWithNamespace: "root/app"}, &gitlab.Group{ID: 1, FullPath: "root"}
	for name, list := range map[string]func() ([]terraformutils.Resource, error){
		"branches": func() ([]terraformutils.Resource, error) {
			return createBranchProtections(t.Context(), client, project)
		},
		"tags": func() ([]terraformutils.Resource, error) { return createTagProtections(t.Context(), client, project) },
		"project": func() ([]terraformutils.Resource, error) {
			return createProjectMembership(t.Context(), client, project)
		},
		"group": func() ([]terraformutils.Resource, error) { return createGroupMembership(t.Context(), client, group) },
	} {
		requests = 0
		if found, err := list(); err != nil || len(found) != 100 || requests != 1 {
			t.Errorf("%s: got %d objects in %d requests, %v", name, len(found), requests, err)
		}
	}
}

func TestGitLabRunnerTokenScrub(t *testing.T) {
	for _, kind := range []string{"gitlab_group", "gitlab_project"} {
		r := terraformutils.NewSimpleResource("7", "test", kind, "gitlab", nil)
		r.Item = map[string]interface{}{"runners_token": "private-item", "name": "team"}
		r.InstanceState.Attributes["runners_token"] = "private-flat"
		r.InstanceState.SetTypedAttributes(json.RawMessage(`{"runners_token":"private-typed","name":"team","items":[9007199254740993]}`))
		var service GitLabService
		service.Resources = []terraformutils.Resource{r}
		if err := credentialtest.Convert(&service); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(service.Resources)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("private-")) || !r.InstanceState.HasCurrentTypedAttributes() || !bytes.Contains(r.InstanceState.TypedAttributes, []byte(`"items":[9007199254740993]`)) || r.Item["name"] != "team" {
			t.Errorf("%s leaked a registration token or lost unrelated state", kind)
		}
	}
}

func TestGitLabRejectsUnsafeFilters(t *testing.T) {
	var p GitLabProvider
	for _, filter := range []string{"group_variable=example", "Type=gitlab_project_variable;Name=value;Value=example", "gitlab_project_value=example", "Name=runners_token;Value=example"} {
		err := p.ValidateFilters([]string{filter}, nil)
		if err == nil || strings.Contains(err.Error(), "example") {
			t.Fatalf("expected redacted filter rejection, got %v", err)
		}
	}
	if err := p.ValidateFilters([]string{"project_membership='91:17'"}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTagProtectionKeepsOneGrantee(t *testing.T) {
	role := map[string]any{"access_level": "developer"}
	user := map[string]any{"access_level": "maintainer", "user_id": "789"}
	r := terraformutils.NewSimpleResource("91:v*", "v", "gitlab_tag_protection", "gitlab", nil)
	r.Item = map[string]any{"create_access_level": "maintainer", "allowed_to_create": []any{role, user}}
	g := ProjectGenerator{}
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if role["access_level"] != "developer" || user["access_level"] != nil || user["user_id"] != "789" || r.Item["create_access_level"] != "maintainer" {
		t.Fatalf("ambiguous tag grantee: %v", r.Item)
	}
}
