// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/compute/v1"
)

func TestGoogleImportScope(t *testing.T) {
	var p GCPProvider
	scope := func() string {
		t.Helper()
		key, err := p.VerifiedImportScope(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "first")
	if err := p.Init([]string{"global"}); err != nil {
		t.Fatal(err)
	}
	original := scope()
	t.Setenv("GOOGLE_CLOUD_PROJECT", "second")
	if original != scope() {
		t.Fatal("environment change retargeted initialized provider")
	}
	if err := p.Init([]string{"global"}); err != nil || original == scope() {
		t.Fatal("implicit projects shared an owner")
	}
	if err := p.Init([]string{"global", "first"}); err != nil || original != scope() {
		t.Fatal("explicit and implicit selection of the same project differ")
	}

	previous := newComputeService
	t.Cleanup(func() { newComputeService = previous })
	newComputeService = func(context.Context) (*compute.Service, error) {
		t.Fatal("replay contacted the Compute API")
		return nil, nil
	}
	for _, args := range [][]string{{"global", "first", "beta"}, {"us-west1", "first"}} {
		if err := p.InitPlan(args); err != nil {
			t.Fatal(err)
		}
		block := p.GetProviderData()["provider"].(map[string]any)[p.GetName()].(map[string]any)
		if block["project"] != "first" || scope() == original {
			t.Fatal("replay lost the project, variant or region")
		}
	}
	if err := p.InitPlan([]string{"global"}); err == nil {
		t.Fatal("missing replay project silently resolved from the environment")
	}
}

func TestGCPProviderInitRequiresRegion(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	provider := GCPProvider{
		projectName:  "old-project",
		region:       compute.Region{Name: "old-region"},
		providerType: "beta",
	}
	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected missing region error")
	}
	if !strings.Contains(err.Error(), "gcp region must be provided") {
		t.Fatalf("Init error = %q, want missing region", err)
	}
	if provider.projectName != "" {
		t.Fatalf("projectName = %q, want empty after failed init", provider.projectName)
	}
	if provider.region.Name != "" {
		t.Fatalf("region.Name = %q, want empty after failed init", provider.region.Name)
	}
	if provider.providerType != "" {
		t.Fatalf("providerType = %q, want empty after failed init", provider.providerType)
	}
}

func TestGCPProviderInitRejectsTrailingArgs(t *testing.T) {
	for _, variant := range []string{"", "beta"} {
		p := GCPProvider{}
		if err := p.Init([]string{"global", "demo", variant, "extra"}); err == nil {
			t.Errorf("accepted trailing argument for provider type %q", variant)
		}
	}
}

func TestGCPProviderInitAllowsDefaultProviderType(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	provider := GCPProvider{}
	if err := provider.Init([]string{"global"}); err != nil {
		t.Fatalf("Init returned error: %v", err)
	}
	if provider.GetName() != "google" {
		t.Fatalf("GetName() = %q, want %q", provider.GetName(), "google")
	}
}

func TestGCPProviderInitClearsProviderTypeWhenOmitted(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")

	provider := GCPProvider{}
	if err := provider.Init([]string{"global", "explicit-project", "beta"}); err != nil {
		t.Fatalf("Init with beta provider returned error: %v", err)
	}
	if provider.GetConfig().GetAttr("project").AsString() != "explicit-project" {
		t.Fatal("beta refresh did not use the selected project")
	}
	if provider.GetName() != "google-beta" {
		t.Fatalf("GetName() = %q, want %q", provider.GetName(), "google-beta")
	}

	if err := provider.Init([]string{"global"}); err != nil {
		t.Fatalf("Init without provider type returned error: %v", err)
	}
	if provider.GetConfig().GetAttr("project").AsString() != "test-project" {
		t.Fatal("stable refresh kept the old project")
	}
	if provider.GetName() != "google" {
		t.Fatalf("GetName() = %q, want %q", provider.GetName(), "google")
	}
}

func TestGCPProviderInitReturnsNonGlobalRegionLookupError(t *testing.T) {
	t.Setenv("GOOGLE_CLOUD_PROJECT", "test-project")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "{\"error\":{\"message\":\"private remote text\"}}", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)

	originalNewComputeService := newComputeService
	t.Cleanup(func() {
		newComputeService = originalNewComputeService
	})
	newComputeService = func(ctx context.Context) (*compute.Service, error) {
		return newTestComputeService(ctx, t, server.URL+"/"), nil
	}

	provider := GCPProvider{
		projectName:  "old-project",
		region:       compute.Region{Name: "old-region"},
		providerType: "beta",
	}
	err := provider.Init([]string{"us-west1"})
	if err == nil {
		t.Fatal("expected region lookup error")
	}
	want := `cannot read region "us-west1" of project "test-project"`
	if !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private") {
		t.Fatalf("Init error = %q, want only the guidance %q", err, want)
	}
	if provider.projectName != "" {
		t.Fatalf("projectName = %q, want empty after failed region lookup", provider.projectName)
	}
	if provider.region.Name != "" {
		t.Fatalf("region.Name = %q, want empty after failed region lookup", provider.region.Name)
	}
	if provider.providerType != "" {
		t.Fatalf("providerType = %q, want empty after failed region lookup", provider.providerType)
	}
}

func TestGCPProviderInitRequiresZones(t *testing.T) {
	const zones = "https://www.googleapis.com/compute/v1/projects/demo/zones/"
	for body, wantErr := range map[string]string{
		`{"name":"us-west1","zones":["` + zones + `us-west1-a"]}`: "",
		`{"name":"us-west1"}`: "no usable zone list",
		`{"name":"us-west1","zones":["` + zones + `us-west1-a","` + zones + `"]}`:           "no usable zone list",
		`{"name":"us-west1","zones":["` + zones + `us-west1-a","` + zones + `us-east1-b"]}`: "no usable zone list",
		`{"name":"us-east1","zones":["` + zones + `us-east1-b"]}`:                           "another region",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		t.Cleanup(server.Close)
		previous := newComputeService
		t.Cleanup(func() { newComputeService = previous })
		newComputeService = func(ctx context.Context) (*compute.Service, error) {
			return newTestComputeService(ctx, t, server.URL+"/"), nil
		}
		err := (&GCPProvider{}).Init([]string{"us-west1", "demo"})
		if (err == nil) != (wantErr == "") || (err != nil && !strings.Contains(err.Error(), wantErr)) {
			t.Errorf("%s: want error %q, got %v", body, wantErr, err)
		}
	}
}
