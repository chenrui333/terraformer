// SPDX-License-Identifier: Apache-2.0

package heroku

import (
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	heroku "github.com/heroku/heroku-go/v6"
)

func TestVerboseHerokuDiscoveryIsolatesCredentialsAndResponses(t *testing.T) {
	const token = "fixture-first"
	const denied = "private-denial-body"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, password, ok := r.BasicAuth(); !ok || password != token {
			t.Error("discovery did not use the original service's credentials")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"id":"forbidden","message":"` + denied + `"}`))
	}))
	t.Cleanup(server.Close)

	var output strings.Builder
	defer log.SetOutput(log.Writer())
	log.SetOutput(&output)

	service := &HerokuService{}
	service.Verbose = true
	service.SetArgs(map[string]interface{}{"api_key": token})
	first := service.generateService()
	first.URL = server.URL
	// A second import must not change the first client's authentication.
	service.SetArgs(map[string]interface{}{"api_key": "fixture-second"})
	service.generateService()
	_, err := first.PipelineList(t.Context(), nil)
	var apiErr heroku.Error
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
		t.Fatal("expected a forbidden response from pipeline discovery")
	}
	basic := base64.StdEncoding.EncodeToString([]byte(":" + token))
	for _, marker := range []string{token, basic, denied} {
		if strings.Contains(output.String(), marker) {
			t.Fatal("verbose discovery logged credentials or the response body")
		}
	}
}

func TestHerokuProviderInitClearsStateWhenArgsOmitted(t *testing.T) {
	provider := HerokuProvider{
		apiKey: "old-key",
		team:   "old-team",
	}

	if err := provider.Init(nil); err != nil {
		t.Fatalf("expected Init to succeed: %v", err)
	}
	if provider.apiKey != "" {
		t.Fatalf("apiKey = %q, want empty", provider.apiKey)
	}
	if provider.team != "" {
		t.Fatalf("team = %q, want empty", provider.team)
	}
}

func TestDeniedLogDrainsStopDiscovery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"id":"forbidden","message":"denied"}`))
	}))
	defer server.Close()
	service := heroku.NewService(server.Client())
	service.URL = server.URL
	g := &AppGenerator{}
	if err := g.loadDrains(t.Context(), service, g.Selection(appKinds).Below("drain", "app"), heroku.App{ID: "app"}); err == nil || len(g.Resources) != 0 {
		t.Fatalf("got %v, %v; want the denial", g.Resources, err)
	}
}
