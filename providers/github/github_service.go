// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/google/go-github/v94/github"
	"golang.org/x/oauth2"
)

const githubDefaultURL = "https://api.github.com/"

func isNotFound(err error) bool {
	var response *github.ErrorResponse
	return errors.As(err, &response) && response.Response != nil && response.Response.StatusCode == http.StatusNotFound
}

// Installation tokens act as an app, not as a user with a repository role.
func (g *GithubService) usesInstallationToken() bool {
	appID, _ := g.Args["app_id"].(int64)
	installationID, _ := g.Args["installation_id"].(int64)
	pem, _ := g.Args["pem"].(string)
	token, _ := g.Args["token"].(string)
	return (appID != 0 && installationID != 0 && pem != "") || strings.HasPrefix(token, "ghs_")
}

type GithubService struct { //nolint
	terraformutils.Service
	ctx context.Context
}

// UseContext ends requests, and waits between them, with the command.
func (g *GithubService) UseContext(ctx context.Context) { g.ctx = ctx }

func (g *GithubService) context() context.Context {
	if g.ctx == nil {
		return context.Background()
	}
	return g.ctx
}

// installationTokens lets go-github send app tokens only to the configured API.
type installationTokens struct {
	app *ghinstallation.Transport
}

func (s installationTokens) Token() (*oauth2.Token, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	token, err := s.app.Token(ctx)
	if err != nil {
		return nil, err
	}
	// Without an expiry, oauth2 would reuse the first token for the whole import.
	_, refreshAt, err := s.app.Expiry()
	if err != nil {
		return nil, err
	}
	return &oauth2.Token{AccessToken: token, TokenType: "token", Expiry: refreshAt}, nil
}

func (g *GithubService) createClient() (*github.Client, error) {
	baseURL, err := normalizeGithubBaseURL(g.GetArgs()["base_url"].(string))
	if err != nil {
		return nil, err
	}
	var tokens oauth2.TokenSource
	if g.Args["app_id"].(int64) != 0 && g.Args["installation_id"].(int64) != 0 && g.Args["pem"].(string) != "" {
		itr, err := ghinstallation.New(http.DefaultTransport, g.Args["app_id"].(int64), g.Args["installation_id"].(int64), []byte(g.Args["pem"].(string)))
		if err != nil {
			return nil, err
		}
		// The installation token exchange has its own URL independent of
		// go-github's REST client. Both must target the same API prefix.
		itr.BaseURL = baseURL
		tokens = installationTokens{itr}
	} else {
		tokens = oauth2.StaticTokenSource(&oauth2.Token{AccessToken: g.Args["token"].(string)})
	}
	tokens = oauth2.ReuseTokenSource(nil, tokens)
	waits, _ := g.Args["rate_limit_wait"].(*RateLimitWait)
	if waits == nil {
		waits = NewRateLimitWait(DefaultRateLimitWait)
	}
	graph, err := url.Parse(graphQLEndpoint(baseURL))
	if err != nil {
		return nil, err
	}
	options := []github.ClientOptionsFunc{
		github.WithTokenSource(tokens), github.WithDisableRateLimitCheck(),
		github.WithTransport(&rateLimitTransport{base: http.DefaultTransport, graph: graph.Path, tokens: tokens, waits: waits}),
	}
	if baseURL != githubDefaultURL {
		options = append(options, github.WithURLs(&baseURL, &baseURL))
	}
	return github.NewClient(options...)
}

// Mirror integrations/github v6.13.0's getBaseURL and REST path selection:
// GHES uses api/v3 under the deployment prefix; hosted APIs use the root.
func normalizeGithubBaseURL(baseURL string) (string, error) {
	if baseURL == "" {
		return githubDefaultURL, nil
	}
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return "", errors.New("github: invalid base_url")
	}
	if parsed.User != nil {
		return "", errors.New("github: invalid base_url: credentials are not allowed")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return "", errors.New("github: invalid base_url: query parameters are not allowed")
	}
	if parsed.Fragment != "" {
		return "", errors.New("github: invalid base_url: fragments are not allowed")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("github: invalid base_url: scheme must be http or https")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", errors.New("github: invalid base_url: host is required")
	}
	if parsed.Scheme == "http" && !net.ParseIP(host).IsLoopback() {
		return "", errors.New("github: base_url must use HTTPS outside loopback")
	}
	if parsed.RawPath != "" {
		return "", errors.New("github: use a canonical API path in base_url")
	}
	parsed = parsed.JoinPath("/")
	port := parsed.Port()
	switch {
	case host == "github.com", host == "api.github.com":
		parsed.Host = "api.github.com"
	case strings.HasSuffix(host, ".ghe.com"):
		tenant := strings.TrimPrefix(strings.TrimSuffix(host, ".ghe.com"), "api.")
		if tenant == "" || strings.Contains(tenant, ".") {
			return "", errors.New("github: expected a single tenant in the hosted API base_url")
		}
		parsed.Host = "api." + tenant + ".ghe.com"
	default:
		parsed.Host = strings.ToLower(parsed.Host)
		if !strings.HasSuffix(parsed.Path, "/api/v3/") {
			parsed = parsed.JoinPath("api/v3/")
		}
		return parsed.String(), nil
	}
	// The provider compares URL.Host, not Hostname(). An explicit port
	// would make it treat a hosted API as GHES and append /api/v3/.
	if port != "" && port != "443" {
		return "", errors.New("github: hosted API base_url requires HTTPS port 443")
	}
	if parsed.Path != "/" {
		return "", errors.New("github: hosted API base_url must not contain a path")
	}
	return parsed.String(), nil
}
