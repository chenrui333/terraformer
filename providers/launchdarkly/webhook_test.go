// SPDX-License-Identifier: Apache-2.0

package launchdarkly

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

type launchDarklyResponder func(*http.Request) (*http.Response, error)

func (f launchDarklyResponder) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// serveLaunchDarkly answers raw API requests, whose host is fixed.
func serveLaunchDarkly(t *testing.T, respond func(uri string) (int, string)) {
	t.Helper()
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = launchDarklyResponder(func(r *http.Request) (*http.Response, error) {
		status, body := respond(r.URL.RequestURI())
		return &http.Response{
			StatusCode: status, Status: http.StatusText(status), Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(body)), Request: r,
		}, nil
	})
}

func importWebhooks(t *testing.T, filter string) ([]terraformutils.Resource, error) {
	t.Helper()
	p := &LaunchDarklyProvider{apiKey: "test-token", ctx: context.Background()}
	if err := p.InitService("webhook", false); err != nil {
		t.Fatal(err)
	}
	if filter != "" {
		if err := p.Service.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
	}
	err := p.Service.InitResources()
	p.Service.InitialCleanup()
	return p.Service.GetResources(), err
}

const signedWebhooks = `{"_links":{},"items":[
	{"_links":{},"_id":"hook-plain","name":"plain","url":"https://example.com/a","on":true,"tags":[]},
	{"_links":{},"_id":"hook-signed","name":"signed","url":"https://example.com/b","on":true,"tags":[],"secret":"canary-secret"},
	{"_links":{},"_id":"hook-empty","name":"empty","url":"https://example.com/c","on":true,"tags":[],"secret":""}]}`

func TestSignedWebhooksAreNotImported(t *testing.T) {
	serveLaunchDarkly(t, func(string) (int, string) { return http.StatusOK, signedWebhooks })
	for _, tc := range []struct {
		filter, wantIDs, wantErr string
	}{
		{"", "hook-plain hook-empty", ""},
		{"webhook=hook-plain", "hook-plain", ""},
		{"webhook=hook-signed", "", `launchdarkly_webhook "hook-signed"`},
		{"webhook=hook-plain:hook-signed", "", `launchdarkly_webhook "hook-signed"`},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			resources, err := importWebhooks(t, tc.filter)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || strings.Contains(err.Error(), "canary-secret") {
					t.Fatalf("error = %v, want a refusal of %s", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, r := range resources {
				ids = append(ids, r.InstanceState.ID)
			}
			if got := strings.Join(ids, " "); got != tc.wantIDs {
				t.Fatalf("webhooks = %q, want %q", got, tc.wantIDs)
			}
		})
	}
}

// The provider reads the webhook again, so a secret can first appear there.
func TestRefreshedWebhookSecretIsNotExported(t *testing.T) {
	for _, exact := range []bool{false, true} {
		var g WebhookGenerator
		g.ProviderName = "launchdarkly"
		if exact {
			if err := g.ParseFilters([]string{"webhook=hook-signed"}); err != nil {
				t.Fatal(err)
			}
		}
		for id, secret := range map[string]any{"hook-plain": nil, "hook-signed": "canary-secret"} {
			r := terraformutils.NewSimpleResource(id, id, "launchdarkly_webhook", "launchdarkly", nil)
			r.Item = map[string]any{"url": "https://example.com"}
			if secret != nil {
				r.Item["secret"] = secret
			}
			g.Resources = append(g.Resources, r)
		}
		err := credentialtest.Convert(&g)
		if exact {
			if err == nil || strings.Contains(err.Error(), "canary-secret") {
				t.Fatalf("error = %v, want a refusal without the secret", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		output, err := json.Marshal(g.Resources)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.Resources) != 1 || strings.Contains(string(output), "canary-secret") {
			t.Fatalf("exported %d webhooks, want only the unsigned one", len(g.Resources))
		}
	}
}
