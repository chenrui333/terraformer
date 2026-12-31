// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/providers/gcp"
	"github.com/chenrui333/terraformer/terraformutils"
)

func googlePlanFixture(name string, args []string) *ImportPlan {
	return &ImportPlan{
		Provider:         name,
		Args:             args,
		Options:          ImportOptions{Resources: []string{"networks"}, PathPattern: DefaultPathPattern, PathOutput: DefaultPathOutput, Output: "hcl"},
		ImportedResource: map[string][]terraformutils.Resource{"networks": nil},
	}
}

func TestGooglePlanProvider(t *testing.T) {
	factories := map[string]func() terraformutils.ProviderGenerator{
		"google": func() terraformutils.ProviderGenerator { return &gcp.GCPProvider{} },
	}
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"google", []string{"global", "demo"}},
		{"google", []string{"global", "demo", ""}},
		{"google-beta", []string{"global", "demo", "beta"}},
	} {
		p, err := initSavedPlan(googlePlanFixture(tt.name, tt.args), factories)
		if err != nil {
			t.Fatal(err)
		}
		if p.GetName() != tt.name {
			t.Fatalf("plan %q resolved to %q", tt.name, p.GetName())
		}
		if err := p.InitService("networks", false); err != nil || p.GetService().GetArgs()["project"] != "demo" {
			t.Fatalf("lost plan project: %v", err)
		}
	}
	if _, err := initSavedPlan(googlePlanFixture("google-beta", []string{"global", "demo", "beta"}), nil); err == nil {
		t.Fatal("accepted beta in a build without Google")
	}
}

func TestGoogleSavedStateMatchesVariant(t *testing.T) {
	for _, tc := range []struct {
		provider, override string
		wantErr            bool
	}{
		{"google-beta", "google-beta", false},
		{"google-beta", "google", true},
		{"google-beta", "", true},
		{"google", "google-beta", true},
		{"google", "", false},
	} {
		plan := googlePlanFixture(tc.provider, []string{"global", "demo"})
		if tc.provider == "google-beta" {
			plan.Args = append(plan.Args, "beta")
		}
		row := terraformutils.NewSimpleResource("id", "test", "google_compute_network", tc.provider, nil)
		row.Item = map[string]interface{}{"name": "test"}
		if tc.override != "" {
			row.Item["provider"] = tc.override
		}
		plan.ImportedResource["networks"] = []terraformutils.Resource{row}
		_, err := initSavedPlan(plan, map[string]func() terraformutils.ProviderGenerator{
			"google": func() terraformutils.ProviderGenerator { return &gcp.GCPProvider{} },
		})
		if (err != nil) != tc.wantErr {
			t.Errorf("state %q, HCL %q: %v", tc.provider, tc.override, err)
		}
	}
}

func TestGooglePlanRejectsInvalidVariantBeforeInit(t *testing.T) {
	factories := map[string]func() terraformutils.ProviderGenerator{
		"google": func() terraformutils.ProviderGenerator {
			t.Fatal("invalid plan reached Google factory")
			return nil
		},
	}
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"google-beta", nil},
		{"google-beta", []string{"global", "demo"}},
		{"google-beta", []string{"global", "demo", ""}},
		{"google-beta", []string{"global", "demo", "alpha"}},
		{"google-beta", []string{"", "demo", "beta"}},
		{"google-beta", []string{"global", "", "beta"}},
		{"google-beta", []string{"global", "demo", "beta", "extra"}},
		{"google", []string{"global", "demo", "beta"}},
		{"google-alpha", []string{"global", "demo", "alpha"}},
	} {
		if _, err := initSavedPlan(googlePlanFixture(tt.name, tt.args), factories); err == nil {
			t.Errorf("accepted invalid plan %s %q", tt.name, tt.args)
		} else if tt.name == "google-beta" && !strings.Contains(err.Error(), `provider type "beta"`) {
			t.Errorf("missing required variant in error: %v", err)
		}
	}
}
