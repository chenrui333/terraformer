//go:build !tfm_select || tfm_github

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

func TestGitHubRejectsUnsafeScopesBeforeDiscovery(t *testing.T) {
	// A missed preflight must still stop before starting a provider plugin.
	t.Setenv("GITHUB_APP_ID", "not-a-number")
	for _, tc := range []struct {
		name string
		plan bool
		args []string
		want string
	}{
		{"missing owner", false, nil, "--owner"},
		{"negative wait", false, []string{"--owner=acme", "--rate-limit-wait=-1s"}, "--rate-limit-wait"},
		{"invalid second owner", false, []string{"--owner=acme,../acme"}, "--owner"},
		{"duplicate owner", false, []string{"--owner=acme,ACME"}, "duplicate"},
		{"shared state", false, []string{"--owner=acme,other", "--path-pattern={output}/{service}"}, "collision"},
		{"shared plan", true, []string{"--owner=acme,other", "--path-pattern={output}/{provider}/../{service}"}, "collision"},
		{"token in plan", true, []string{"--owner=acme", "--token=fixture-value"}, "GITHUB_TOKEN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newCmdGithubImporter(ImportOptions{Plan: tc.plan})
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			cmd.SetArgs(append([]string{"--resources=teams"}, tc.args...))
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "fixture-value") {
				t.Fatalf("expected preflight error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestGitHubReplayRequiresTrustedEndpoint(t *testing.T) {
	t.Setenv("GITHUB_APP_ID", "123")
	t.Setenv("GITHUB_APP_INSTALLATION_ID", "456")
	t.Setenv("GITHUB_APP_PEM_FILE", "discovery-only")
	t.Setenv("GITHUB_TOKEN", "")
	const enterprise = "https://git.example.org/tenant"
	for _, tc := range []struct {
		name, saved, trusted, want string
	}{
		{"public", "", "", "https://api.github.com/"},
		{"public HTTPS port", "https://github.com:443/", "", "https://api.github.com/"},
		{"tenant HTTPS port", "https://acme.ghe.com:443", "https://api.acme.ghe.com", "https://api.acme.ghe.com/"},
		{"enterprise port mismatch", "https://git.example.org:8443/tenant", enterprise, ""},
		{"enterprise", enterprise, enterprise + "/api/v3/", enterprise + "/api/v3/"},
		{"missing endpoint", enterprise, "", ""},
		{"changed endpoint", "https://edited.invalid", enterprise, ""},
		{"changed path", enterprise + "/other", enterprise, ""},
		{"changed public", "", enterprise, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITHUB_BASE_URL", tc.trusted)
			_, plan, _ := replayFixture(t)
			plan.Provider, plan.Version = "github", version.Version
			plan.VerifiedScope = strings.Repeat("b", 64)
			plan.Args = []string{"acme", "legacy-token", tc.saved}
			row := replayResource("example", "example", "github_repository")
			row.Provider = plan.Provider
			plan.Options.Resources = []string{"repositories"}
			plan.ImportedResource = map[string][]terraformutils.Resource{"repositories": {row}}
			root := NewCmdRoot()
			root.SetArgs([]string{"import", "plan", writeReplayPlan(t, *plan)})
			err := root.Execute()
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "GITHUB_BASE_URL") || strings.Contains(err.Error(), "legacy-token") {
					t.Fatalf("expected redacted replay target error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			config := string(savedFile(t, filepath.Join(plan.Options.PathOutput, "github", "repositories", "provider.tf")))
			if !strings.Contains(config, tc.want) || strings.Contains(config, "discovery-only") || strings.Contains(config, "legacy-token") {
				t.Error("generated GitHub provider lost the trusted endpoint or included credentials")
			}
			plan.VerifiedScope = ""
			root = NewCmdRoot()
			root.SetArgs([]string{"import", "plan", writeReplayPlan(t, *plan)})
			if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "verified inventory scope") {
				t.Fatalf("accepted a pre-verification GitHub plan: %v", err)
			}
		})
	}
}

func TestGitHubRetiredProjectsBeforeExpansion(t *testing.T) {
	for _, options := range []ImportOptions{
		{Resources: []string{"*", "organization_projects"}},
		{Resources: []string{"organization"}, Filter: []string{"github_organization_project=private-id"}},
		{Resources: []string{"*"}, Filter: []string{"Type=organization_project;Name=id;Value=private-id"}},
	} {
		scopes, err := githubImportScopes(options, []string{"demo"})
		if err == nil || !strings.Contains(err.Error(), "github_organization_project") || strings.Contains(err.Error(), "private-id") || len(scopes) != 0 {
			t.Fatalf("expected retirement error before discovery, got %v, %v", scopes, err)
		}
	}
}

func TestGitHubOwnerDestinations(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		owners  []string
		paths   []string
	}{
		{DefaultPathPattern, []string{"acme", "other"}, []string{"out/github/acme/teams/", "out/github/other/teams/"}},
		{"{output}/{provider}", []string{"acme", "other"}, []string{"out/github/acme", "out/github/other"}},
		{"{output}/{service}", []string{"acme"}, []string{"out/teams"}},
	} {
		options := ImportOptions{Resources: []string{"teams"}, PathOutput: "out", PathPattern: tc.pattern}
		scopes, err := githubImportScopes(options, tc.owners)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, scope := range scopes {
			paths = append(paths, Path(scope.PathPattern, "github", "teams", scope.PathOutput))
		}
		if !slices.Equal(paths, tc.paths) {
			t.Errorf("destinations = %v, want %v", paths, tc.paths)
		}
	}
}

func TestGitHubEnvironmentVariablesRequireExplicitSelection(t *testing.T) {
	for _, tc := range []struct {
		resources []string
		want      bool
	}{
		{[]string{"*"}, false},
		{[]string{"organization", "*"}, false},
		{[]string{"*", "actions_variables", "repository_environments"}, false},
		{[]string{"*", "environment_variables"}, false},
		{[]string{"actions_variables", "repository_environments"}, false},
		{[]string{"environment_variables"}, true},
	} {
		opts := githubImportOptions(ImportOptions{Resources: tc.resources}, "acme")
		selected, err := filterValidationResources(newGitHubProvider(), opts.Resources, opts.Excludes)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(selected, "environment_variables") != tc.want {
			t.Errorf("resources %v: environment variable discovery = %v, want %v", tc.resources, !tc.want, tc.want)
		}
	}
}

func TestGitHubOrganizationOwnership(t *testing.T) {
	t.Setenv("GITHUB_APP_ID", "")
	t.Setenv("GITHUB_APP_INSTALLATION_ID", "")
	t.Setenv("GITHUB_APP_PEM_FILE", "")
	const (
		base   = "generated/github/acme/"
		member = "github_membership.tfer--alice=acme:alice"
		block  = "github_organization_block.tfer--bob=bob"
	)
	for _, tc := range []struct {
		name      string
		resources []string
		excludes  []string
		calls     []string
		addresses []string
	}{
		{
			name:      "wildcard",
			resources: []string{"*"},
			calls:     []string{"actions/runner-groups", "actions/variables", "repos", "repos", "members", "blocks", "rulesets", "hooks", "repos", "repos", "repos", "teams", "user/keys"},
			addresses: []string{base + "members/" + member, base + "organization_blocks/" + block},
		},
		{
			name:      "wildcard without memberships",
			resources: []string{"*"},
			excludes:  []string{"members"},
			calls:     []string{"actions/runner-groups", "actions/variables", "repos", "repos", "blocks", "rulesets", "hooks", "repos", "repos", "repos", "teams", "user/keys"},
			addresses: []string{base + "organization_blocks/" + block},
		},
		{
			name:      "wildcard with explicit aggregate and individual services excluded",
			resources: []string{"*", "organization"},
			excludes:  []string{"members", "organization_blocks"},
			calls:     []string{"actions/runner-groups", "actions/variables", "repos", "repos", "members", "blocks", "rulesets", "hooks", "repos", "repos", "repos", "teams", "user/keys"},
			addresses: []string{base + "organization/" + member, base + "organization/" + block},
		},
		{
			name:      "explicit aggregate",
			resources: []string{"organization"},
			calls:     []string{"members", "blocks"},
			addresses: []string{base + "organization/" + member, base + "organization/" + block},
		},
		{
			name:      "overlap removed by exclusion",
			resources: []string{"organization", "members"},
			excludes:  []string{"organization"},
			calls:     []string{"members"},
			addresses: []string{base + "members/" + member},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := strings.TrimPrefix(r.URL.Path, "/api/v3/")
				path = strings.TrimPrefix(path, "orgs/acme/")
				calls = append(calls, path)
				w.Header().Set("Content-Type", "application/json")
				switch path {
				case "members":
					_, _ = w.Write([]byte(`[{"login":"alice"}]`))
				case "blocks":
					_, _ = w.Write([]byte(`[{"login":"bob"}]`))
				case "projectsV2":
					_, _ = w.Write([]byte(`[{"id":42}]`))
				case "actions/runner-groups":
					_, _ = w.Write([]byte(`{"total_count":0,"runner_groups":[]}`))
				case "actions/variables":
					_, _ = w.Write([]byte(`{"total_count":0,"variables":[]}`))
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			}))
			t.Cleanup(server.Close)
			provider := newGitHubProvider()
			if err := provider.Init([]string{"acme", "test-token", server.URL}); err != nil {
				t.Fatal(err)
			}
			opts := githubImportOptions(ImportOptions{Resources: tc.resources, Excludes: tc.excludes, PathPattern: DefaultPathPattern}, "acme")
			selected, err := filterValidationResources(provider, opts.Resources, opts.Excludes)
			if err != nil {
				t.Fatal(err)
			}
			if err := validateImport(provider, selected); err != nil {
				t.Fatal(err)
			}
			var addresses []string
			for _, name := range selected {
				if err := provider.InitService(name, false); err != nil {
					t.Fatal(err)
				}
				service := provider.GetService()
				if err := service.InitResources(); err != nil {
					t.Fatal(err)
				}
				path := Path(opts.PathPattern, provider.GetName(), name, DefaultPathOutput)
				for _, resource := range service.GetResources() {
					addresses = append(addresses, path+resource.InstanceInfo.Id+"="+resource.InstanceState.ID)
				}
			}
			if !slices.Equal(calls, tc.calls) || !slices.Equal(addresses, tc.addresses) {
				t.Fatalf("got calls %v and addresses %v, want %v and %v", calls, addresses, tc.calls, tc.addresses)
			}
		})
	}
}

func TestGitHubOrganizationOverlapFailsPreflight(t *testing.T) {
	provider := newGitHubProvider()
	for _, tc := range []struct {
		resources []string
		conflict  string
	}{
		{[]string{"members", "organization"}, "members"},
		{[]string{"organization_blocks", "organization"}, "organization_blocks"},
		{[]string{"*", "organization"}, "members"},
		{[]string{"organization", "*"}, "members"},
	} {
		opts := githubImportOptions(ImportOptions{Resources: tc.resources}, "acme")
		selected, err := filterValidationResources(provider, opts.Resources, opts.Excludes)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateImport(provider, selected); err == nil || !strings.Contains(err.Error(), "organization already includes "+tc.conflict) {
			t.Errorf("expected overlap error for %v, got %v", tc.resources, err)
		}
	}
	if err := validateImport(provider, []string{"organization", "organization_webhooks"}); err != nil {
		t.Fatalf("webhooks are not owned by organization: %v", err)
	}
}
