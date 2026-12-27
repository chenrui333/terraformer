// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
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
	projects, err := createProjects(t.Context(), client, "team")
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
