// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	githubAPI "github.com/google/go-github/v94/github"
)

func TestGithubProviderServiceRegistration(t *testing.T) {
	var provider GithubProvider

	if got := provider.GetName(); got != "github" {
		t.Fatalf("GetName() = %q, want github", got)
	}

	services := provider.GetSupportedService()
	for _, name := range []string{
		"actions_permissions",
		"actions_runner_groups",
		"actions_variables",
		"environment_variables",
		"issue_labels",
		"members",
		"organization",
		"organization_blocks",
		"organization_rulesets",
		"organization_webhooks",
		"repositories",
		"repository_environments",
		"repository_rulesets",
		"teams",
		"user_ssh_keys",
	} {
		if services[name] == nil {
			t.Fatalf("supported services missing %q", name)
		}
	}

	if err := provider.Init([]string{"test-org", "test-token"}); err != nil {
		t.Fatalf("Init returned error: %v", err)
	}
	if err := provider.InitService("repositories", false); err != nil {
		t.Fatalf("InitService returned error: %v", err)
	}
	args := provider.Service.GetArgs()
	if got := args["owner"]; got != "test-org" {
		t.Fatalf("service owner arg = %q, want test-org", got)
	}
	if got := args["token"]; got != "test-token" {
		t.Fatalf("service token arg = %q, want test-token", got)
	}
	if got := args["base_url"]; got != githubDefaultURL {
		t.Fatalf("service base_url arg = %q, want %q", got, githubDefaultURL)
	}

	if err := provider.InitService("missing", false); err == nil {
		t.Fatal("expected unsupported service error")
	}
}

func TestGithubProviderInitEmptyBaseURLUsesPublicDefault(t *testing.T) {
	var provider GithubProvider

	if err := provider.Init([]string{"test-org", "test-token", ""}); err != nil {
		t.Fatalf("Init returned error: %v", err)
	}
	if provider.baseURL != githubDefaultURL {
		t.Fatalf("baseURL = %q, want %q", provider.baseURL, githubDefaultURL)
	}
}

func TestGithubServiceCreateEnterpriseClientUsesNormalizedBaseURL(t *testing.T) {
	var seenPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
			http.Error(w, "unexpected method", http.StatusBadRequest)
			return
		}
		seenPath = r.URL.Path
		if r.URL.Path != "/api/v3/orgs/test-org/repos" {
			t.Errorf("path = %s, want /api/v3/orgs/test-org/repos", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q, want bearer token", got)
			http.Error(w, "unexpected auth", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(server.Close)

	service := &GithubService{}
	service.SetArgs(map[string]interface{}{
		"base_url":        strings.TrimRight(server.URL, "/"),
		"app_id":          int64(0),
		"installation_id": int64(0),
		"pem":             "",
		"token":           "test-token",
	})

	client, err := service.createClient()
	if err != nil {
		t.Fatalf("createClient returned error: %v", err)
	}
	repos, _, err := client.Repositories.ListByOrg(context.Background(), "test-org", &githubAPI.RepositoryListByOrgOptions{
		ListOptions: githubAPI.ListOptions{PerPage: 100},
	})
	if err != nil {
		t.Fatalf("ListByOrg returned error: %v", err)
	}
	if len(repos) != 0 {
		t.Fatalf("repos = %d, want 0", len(repos))
	}
	if seenPath != "/api/v3/orgs/test-org/repos" {
		t.Fatalf("seen path = %q, want enterprise API path", seenPath)
	}
}

func TestGithubHostedAPIEndpoints(t *testing.T) {
	t.Setenv("GITHUB_APP_ID", "")
	t.Setenv("GITHUB_APP_INSTALLATION_ID", "")
	t.Setenv("GITHUB_APP_PEM_FILE", "")
	for _, tc := range []struct{ base, want string }{
		{"", githubDefaultURL},
		{"https://api.github.com", githubDefaultURL},
		{"https://github.com/", githubDefaultURL},
		{"https://github.com:443/", githubDefaultURL},
		{"https://API.GitHub.com:443", githubDefaultURL},
		{"https://Acme.ghe.com:443", "https://api.acme.ghe.com/"},
		{"https://api.acme.ghe.com:443/", "https://api.acme.ghe.com/"},
		{"https://git.example.org:8443/prefix", "https://git.example.org:8443/prefix/api/v3/"},
		{"https://acme.ghe.com", "https://api.acme.ghe.com/"},
		{"https://api.acme.ghe.com/", "https://api.acme.ghe.com/"},
		{"https://api.git.example.org", "https://api.git.example.org/api/v3/"},
	} {
		var p GithubProvider
		if err := p.Init([]string{"test-org", "test-token", tc.base}); err != nil {
			t.Fatal(err)
		}
		if err := p.InitService("repositories", false); err != nil {
			t.Fatal(err)
		}
		service := &GithubService{}
		service.SetArgs(p.Service.GetArgs())
		client, err := service.createClient()
		if err != nil {
			t.Fatal(err)
		}
		if client.BaseURL() != tc.want || p.GetConfig().GetAttr("base_url").AsString() != tc.want {
			t.Errorf("inconsistent discovery and refresh for %q", tc.base)
		}
	}
}

func TestGithubEnterpriseAppUsesDiscoveryEndpoint(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_APP_ID", "123")
	t.Setenv("GITHUB_APP_INSTALLATION_ID", "456")
	t.Setenv("GITHUB_APP_PEM_FILE", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})))
	t.Setenv("GITHUB_TOKEN", "")

	var exchanges atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /tenant/api/v3/app/installations/456/access_tokens":
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				t.Error("expected app JWT for installation token exchange")
			}
			w.WriteHeader(http.StatusCreated)
			// Always due for renewal, so no request may reuse the previous token.
			_, _ = fmt.Fprintf(w, `{"token":"installation-%d","expires_at":%q}`,
				exchanges.Add(1), time.Now().Add(30*time.Second).Format(time.RFC3339))
		case "GET /tenant/api/v3/orgs/test-org/repos":
			if r.Header.Get("Authorization") != fmt.Sprintf("token installation-%d", exchanges.Load()) {
				t.Error("expected the current installation token for repository inventory")
			}
			_, _ = w.Write([]byte(`[{"name":"example"}]`))
		default:
			t.Errorf("unexpected GitHub request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	// Never let a regression issue a real installation token request.
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != server.Listener.Addr().String() {
			return nil, errors.New("request outside enterprise fixture")
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}
	defer transport.CloseIdleConnections()
	http.DefaultTransport = transport

	var p GithubProvider
	if err := p.Init([]string{"test-org", "", server.URL + "/tenant"}); err != nil {
		t.Fatal(err)
	}
	config := p.GetConfig()
	if !config.Type().HasAttribute("base_url") || config.GetAttr("base_url").AsString() != server.URL+"/tenant/api/v3/" {
		t.Error("refresh does not use the discovery API endpoint")
	}
	if err := p.InitService("repositories", false); err != nil {
		t.Fatal(err)
	}
	service := &GithubService{}
	service.SetArgs(p.Service.GetArgs())
	client, err := service.createClient()
	if err != nil {
		t.Fatal(err)
	}
	for want := int32(1); want <= 2; want++ {
		repos, _, err := client.Repositories.ListByOrg(t.Context(), "test-org", nil)
		if err != nil || len(repos) != 1 || repos[0].GetName() != "example" {
			t.Fatalf("enterprise inventory did not use the installation token: %v", err)
		}
		if got := exchanges.Load(); got != want {
			t.Fatalf("installation tokens = %d, want %d", got, want)
		}
	}
}

func TestGithubServiceCreateEnterpriseClientRejectsInvalidBaseURL(t *testing.T) {
	tests := []struct {
		name      string
		baseURL   string
		errorText string
	}{
		{
			name:      "insecure endpoint",
			baseURL:   "http://git.example.org/",
			errorText: "must use HTTPS",
		},
		{
			name:      "unsupported hosted port",
			baseURL:   "https://api.acme.ghe.com:8443",
			errorText: "port 443",
		},
		{
			name:      "ambiguous hosted endpoint",
			baseURL:   "https://api.org.team.ghe.com/",
			errorText: "single tenant",
		},
		{
			name:      "encoded path separator",
			baseURL:   "https://git.example.org/org%2Ftenant",
			errorText: "canonical API path",
		},
		{
			name:      "missing scheme",
			baseURL:   "github.example.com/api/v3",
			errorText: "scheme must be http or https",
		},
		{
			name:      "credentials",
			baseURL:   "https://user:pass@github.example.com/api/v3",
			errorText: "credentials are not allowed",
		},
		{
			name:      "query",
			baseURL:   "https://github.example.com/api/v3?token=secret",
			errorText: "query parameters are not allowed",
		},
		{
			name:      "fragment",
			baseURL:   "https://github.example.com/api/v3#fragment",
			errorText: "fragments are not allowed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &GithubService{}
			service.SetArgs(map[string]interface{}{
				"base_url":        tt.baseURL,
				"app_id":          int64(0),
				"installation_id": int64(0),
				"pem":             "",
				"token":           "test-token",
			})

			client, err := service.createClient()
			if err == nil {
				t.Fatal("expected invalid base_url error")
			}
			if client != nil {
				t.Fatalf("client = %v, want nil", client)
			}
			if !strings.Contains(err.Error(), tt.errorText) {
				t.Fatalf("error = %q, want %q", err, tt.errorText)
			}
		})
	}
}
