// SPDX-License-Identifier: Apache-2.0

package github

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func repositorySettings(t *testing.T, service string, routes map[string]string, filters ...string) ([]string, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[strings.TrimPrefix(r.URL.RequestURI(), "/api/v3")]
		if !ok {
			unexpectedGitHubRequest(t, w, r)
			return
		}
		if status, message, denied := strings.Cut(body, " "); denied && (status == "403" || status == "404") {
			code, _ := strconv.Atoi(status)
			w.WriteHeader(code)
			body = fmt.Sprintf(`{"message":%q}`, message)
		}
		if strings.HasPrefix(body, "loop ") {
			w.Header().Set("Link", fmt.Sprintf(`<http://%s%s?per_page=100&page=2>; rel="next"`, r.Host, r.URL.Path))
			body = body[len("loop "):]
		}
		_, _ = fmt.Fprint(w, body)
	}))
	defer server.Close()
	g := (&GithubProvider{}).GetSupportedService()[service].(*RepositorySettingsGenerator)
	g.SetArgs(map[string]any{"owner": "demo", "org_id": int64(111), "base_url": server.URL, "app_id": int64(0), "token": "fixture"})
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	err := g.InitResources()
	var ids []string
	for _, r := range g.Resources {
		ids = append(ids, r.InstanceInfo.Type+" "+r.InstanceState.ID)
	}
	slices.Sort(ids)
	return ids, err
}

func TestActionsPermissionsRequireOwnerSelection(t *testing.T) {
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	ids, err := repositorySettings(t, "actions_permissions", nil)
	if err != nil || len(ids) != 0 || !strings.Contains(logs.String(), "actions_organization_permissions") || !strings.Contains(logs.String(), "actions_organization_workflow_permissions") {
		t.Fatalf("expected guidance without policy reads, got %v, %v, %s", ids, err, logs.String())
	}
	for _, filter := range []string{"github_actions_organization_permissions=Demo", "actions_organization_workflow_permissions=DEMO"} {
		ids, err := repositorySettings(t, "actions_permissions", nil, filter)
		if err == nil || !strings.Contains(err.Error(), "--owner") || len(ids) != 0 {
			t.Errorf("case mismatch for %s: got %v, %v", filter, ids, err)
		}
	}
}

func TestRepositorySettingsScope(t *testing.T) {
	const repos = "/orgs/demo/repos?per_page=100"
	api := `{"name":"api","full_name":"demo/api"}`
	web := `{"name":"web","full_name":"demo/web"}`
	const rulesets = "/rulesets?includes_parents=false&per_page=100"
	for _, tc := range []struct {
		name, service, filter string
		routes                map[string]string
		want                  []string
		failure               string
	}{
		{
			name: "exact label reads one repository", service: "issue_labels", filter: "issue_label='api:bug'",
			routes: map[string]string{"/repos/demo/api": api, "/repos/demo/api/labels?per_page=100": `[{"name":"bug","default":true},{"name":"area: x"}]`},
			want:   []string{"github_issue_label api:bug"},
		},
		{
			name: "exact login imports only the selected policy", service: "actions_permissions", filter: "actions_organization_permissions=demo",
			routes: map[string]string{"/orgs/demo/actions/permissions": `{"enabled_repositories":"all"}`},
			want:   []string{"github_actions_organization_permissions demo"},
		},
		{
			name: "other owner is not read", service: "actions_permissions", filter: "actions_organization_permissions=other",
		},
		{
			name: "direct group ID skips broad listing", service: "actions_runner_groups", filter: "actions_runner_group=42",
			routes: map[string]string{"/orgs/demo/actions/runner-groups/42": `{"id":42,"default":false,"inherited":false}`},
			want:   []string{"github_actions_runner_group 42"},
		},
		{
			name: "direct lookup cannot adopt inherited group", service: "actions_runner_groups", filter: "actions_runner_group=42",
			routes: map[string]string{"/orgs/demo/actions/runner-groups/42": `{"id":42,"default":false,"inherited":true}`},
		},
		{
			name: "only requested environment", service: "environment_variables", filter: "actions_environment_variable='api:blue??green:REGION'",
			routes: map[string]string{
				"/repos/demo/api": api,
				"/repos/demo/api/environments?per_page=100":                      `{"environments":[{"name":"preview"},{"name":"blue:green"}]}`,
				"/repos/demo/api/environments/blue:green/variables?per_page=100": `{"variables":[{"name":"REGION"},{"name":"OTHER"}]}`,
			},
			want: []string{"github_actions_environment_variable api:blue??green:REGION"},
		},
		{
			name: "ambiguous environment", service: "environment_variables",
			routes:  map[string]string{repos: "[" + api + "]", "/repos/demo/api/environments?per_page=100": `{"environments":[{"name":"blue??green"}]}`},
			failure: "cannot round-trip",
		},
		{
			name: "organization variable reads no repository", service: "actions_variables", filter: "actions_organization_variable=REGION",
			routes: map[string]string{"/orgs/demo/actions/variables?per_page=100": `{"variables":[{"name":"REGION"}]}`},
			want:   []string{"github_actions_organization_variable REGION"},
		},
		{
			name: "deployment policy omits its environment", service: "repository_environments",
			filter: "repository_environment_deployment_policy='api:blue??green:8'",
			routes: map[string]string{
				"/repos/demo/api": api,
				"/repos/demo/api/environments?per_page=100":                                       `{"environments":[{"name":"blue:green","deployment_branch_policy":{"custom_branch_policies":true}}]}`,
				"/repos/demo/api/environments/blue:green/deployment-branch-policies?per_page=100": `{"branch_policies":[{"id":7,"name":"a"},{"id":8,"name":"b"}]}`,
			},
			want: []string{"github_repository_environment_deployment_policy api:blue??green:8"},
		},
		{
			name: "plan without rulesets", service: "repository_rulesets",
			routes: map[string]string{
				repos:                        "[" + api + "," + web + "]",
				"/repos/demo/api" + rulesets: "403 Upgrade to GitHub Pro or make this repository public to enable this feature.",
				"/repos/demo/web" + rulesets: `[{"id":5,"target":"branch","source_type":"Repository"},{"id":6,"target":"branch","source_type":"Organization"}]`,
			},
			want: []string{"github_repository_ruleset 5"},
		},
		{
			name: "denied rulesets", service: "repository_rulesets",
			routes:  map[string]string{repos: "[" + api + "]", "/repos/demo/api" + rulesets: "403 Resource not accessible by integration"},
			failure: "rulesets for api",
		},
		{
			name: "organization plan without rulesets", service: "organization_rulesets",
			routes: map[string]string{"/orgs/demo/rulesets?per_page=100": "403 Upgrade to GitHub Enterprise to enable this feature."},
		},
		{
			name: "denied organization rulesets", service: "organization_rulesets",
			routes:  map[string]string{"/orgs/demo/rulesets?per_page=100": "403 Resource not accessible by integration"},
			failure: "rulesets for demo",
		},
		{
			name: "repository of another owner", service: "issue_labels", filter: "issue_label='gone:bug':'api:bug'",
			routes: map[string]string{
				"/repos/demo/gone": "404 Not Found", "/repos/demo/api": api,
				"/repos/demo/api/labels?per_page=100": `[{"name":"bug"}]`,
			},
			want: []string{"github_issue_label api:bug"},
		},
		{
			name: "denied repository", service: "issue_labels", filter: "issue_label='api:bug'",
			routes:  map[string]string{"/repos/demo/api": "403 Resource not accessible by integration"},
			failure: "get github repository",
		},
		{
			name: "repeated page", service: "organization_rulesets",
			routes: map[string]string{
				"/orgs/demo/rulesets?per_page=100":        `loop []`,
				"/orgs/demo/rulesets?page=2&per_page=100": `loop []`,
			},
			failure: "repeated page",
		},
		{
			name: "foreign repository", service: "issue_labels",
			routes:  map[string]string{repos: `[{"name":"api","full_name":"other/api"}]`},
			failure: "does not belong",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var filters []string
			if tc.filter != "" {
				filters = append(filters, tc.filter)
			}
			got, err := repositorySettings(t, tc.service, tc.routes, filters...)
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("error = %v, want %q", err, tc.failure)
				}
				return
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestActionsPermissionsRejectMissingSelection(t *testing.T) {
	r := terraformutils.NewSimpleResource("demo", "demo", "github_actions_organization_permissions", "github", nil)
	r.InstanceState.Attributes["enabled_repositories"] = "selected"
	r.Item = map[string]any{"enabled_repositories": "selected"}
	g := RepositorySettingsGenerator{}
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err == nil || !strings.Contains(err.Error(), "without enabled repositories") {
		t.Fatalf("expected an unrepresentable repository selection error, got %v", err)
	}
}

func TestRulesetKeepsRequiredEmptyLists(t *testing.T) {
	refs := map[string]any{"include": []any{"~ALL"}}
	r := terraformutils.NewSimpleResource("5", "api_5", "github_repository_ruleset", "github", nil)
	r.Item = map[string]any{"conditions": []any{map[string]any{"ref_name": []any{refs}}}}
	g := RepositorySettingsGenerator{}
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if exclude, ok := refs["exclude"].([]any); !ok || len(exclude) != 0 || len(refs["include"].([]any)) != 1 {
		t.Fatalf("incomplete ref condition: %v", refs)
	}
}

func TestSettingsWithSimilarNamesKeepSeparateAddresses(t *testing.T) {
	g := RepositorySettingsGenerator{}
	for _, id := range []string{"api:release/next", "api:release-002F-next"} {
		g.add(id, id, "issue_label", id)
	}
	if a, b := g.Resources[0].ResourceName, g.Resources[1].ResourceName; a == b {
		t.Fatalf("both labels are named %s", a)
	}
}
