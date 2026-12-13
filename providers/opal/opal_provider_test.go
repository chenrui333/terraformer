// SPDX-License-Identifier: Apache-2.0

package opal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func installOpalPackage(t *testing.T, version string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("TF_DATA_DIR", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	pkg := filepath.Join(dir, "providers", "registry.terraform.io", "opalsecurity", "opal", version, runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "terraform-provider-opal_v"+version), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOpalProviderInitClearsStateOnMissingToken(t *testing.T) {
	installOpalPackage(t, "2.0.2")
	provider := &OpalProvider{}
	t.Setenv("OPAL_AUTH_TOKEN", "token")
	t.Setenv("OPAL_BASE_URL", "https://opal.example.com")

	if err := provider.Init(nil); err != nil {
		t.Fatalf("expected init to succeed: %v", err)
	}
	if provider.token != "token" || provider.baseURL != "https://opal.example.com" {
		t.Fatal("expected provider state to be initialized")
	}

	t.Setenv("OPAL_AUTH_TOKEN", "")
	if err := provider.Init(nil); err == nil {
		t.Fatal("expected init to fail without OPAL_AUTH_TOKEN")
	}
	if provider.token != "" || provider.baseURL != "" {
		t.Fatal("expected stale provider state to be cleared")
	}
}

func TestOpalDiscoveryAndRefreshUseSameAPI(t *testing.T) {
	for _, tc := range []struct {
		version, input, providerURL, apiURL string
	}{
		{"0.0.2", "https://opal.example.org/prefix", "https://opal.example.org/prefix/v1", "https://opal.example.org/prefix/v1"},
		{"0.0.2", "https://opal.example.org//prefix//tenant%2Fblue///v1/", "https://opal.example.org/prefix/tenant%2Fblue/v1", "https://opal.example.org/prefix/tenant%2Fblue/v1"},
		{"0.0.2", "https://v1", "https://v1/v1", "https://v1/v1"},
		{"0.0.2", "https://opal.example.org/tenant%2Fblue/v1/", "https://opal.example.org/tenant%2Fblue/v1", "https://opal.example.org/tenant%2Fblue/v1"},
		{"0.0.5", "https://opal.example.org/tenant%2Fv1", "https://opal.example.org/tenant%2Fv1/v1", "https://opal.example.org/tenant%2Fv1/v1"},
		{"0.0.10", "https://opal.example.org/v1/", "https://opal.example.org", "https://opal.example.org/v1"},
		{"1.0.0", "", "https://api.opal.dev", "https://api.opal.dev/v1"},
		{"2.0.2", "https://opal.example.org/prefix/v1/", "https://opal.example.org/prefix", "https://opal.example.org/prefix/v1"},
		{"2.0.2", "https://v1/", "https://v1", "https://v1/v1"},
		{"2.0.2", "https://v1//prefix///tenant//v1/", "https://v1/prefix/tenant", "https://v1/prefix/tenant/v1"},
		{"2.0.2", "https://opal.example.org/tenant%20blue", "https://opal.example.org/tenant%20blue", "https://opal.example.org/tenant%20blue/v1"},
		{"2.0.2", "https://opal.example.org/café/v1", "https://opal.example.org/caf%C3%A9", "https://opal.example.org/caf%C3%A9/v1"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			installOpalPackage(t, tc.version)
			const token = "opal-test-probe"
			t.Setenv("OPAL_AUTH_TOKEN", token)
			t.Setenv("OPAL_BASE_URL", tc.input)
			var p OpalProvider
			if err := p.Init(nil); err != nil {
				t.Fatal(err)
			}
			if err := p.InitService("owner", false); err != nil {
				t.Fatal(err)
			}
			client, err := p.Service.(*OwnerGenerator).newClient()
			if err != nil {
				t.Fatal(err)
			}
			cfg := client.GetConfig()
			if cfg.Servers[0].URL != tc.apiURL || cfg.DefaultHeader["Authorization"] != "Bearer "+token {
				t.Fatal("discovery did not use the authenticated versioned API endpoint")
			}
			refresh := p.GetConfig()
			if refresh.GetAttr("token").AsString() != token || refresh.GetAttr("base_url").AsString() != tc.providerURL {
				t.Fatal("incorrect provider refresh configuration")
			}
			output, err := json.Marshal(p.GetProviderData())
			if err != nil {
				t.Fatal(err)
			}
			if string(output) != `{"provider":{"opal":{"base_url":"`+tc.providerURL+`"}}}` {
				t.Fatal("expected only the provider-compatible base URL in generated configuration")
			}
		})
	}
}

func TestOpalSchemaCompatibility(t *testing.T) {
	for _, tc := range []struct {
		version, service, missing string
	}{
		{"0.0.1", "owner", "0.0.2"},
		{"0.0.2", "message_channel", "opal_message_channel"},
		{"0.0.5", "message_channel", ""},
		{"0.0.16", "on_call_schedule", "opal_on_call_schedule"},
		{"2.0.2", "on_call_schedule", ""},
		{"3.11.17", "owner", "opal_owner.user_ids"},
	} {
		t.Run(tc.version, func(t *testing.T) {
			installOpalPackage(t, tc.version)
			t.Setenv("OPAL_AUTH_TOKEN", "opal-test-probe")
			t.Setenv("OPAL_BASE_URL", "")
			var p OpalProvider
			err := p.Init(nil)
			if err == nil {
				if err := p.InitService("owner", false); err != nil {
					t.Fatal(err)
				}
				err = p.InitService(tc.service, false)
			}
			if err != nil && p.GetService() != nil {
				t.Fatal("rejected service retained the previous authenticated service")
			}
			if tc.missing == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.missing) || !strings.Contains(err.Error(), "2.0.2") {
				t.Fatalf("expected %s and compatible version guidance, got %v", tc.missing, err)
			}
		})
	}
}

func TestOpalRejectsProviderPathRewrite(t *testing.T) {
	installOpalPackage(t, "2.0.2")
	t.Setenv("OPAL_AUTH_TOKEN", "opal-test-probe")
	t.Setenv("OPAL_BASE_URL", "https://opal.example.org/tenant%2Fblue")
	var p OpalProvider
	if err := p.Init(nil); err == nil || !strings.Contains(err.Error(), "OPAL_BASE_URL") || strings.Contains(err.Error(), "tenant") {
		t.Fatal("expected a redacted diagnostic for the provider's encoded slash rewrite")
	}
}

func TestOpalRejectsUnsafeEndpointsWithoutEchoingCredentials(t *testing.T) {
	t.Setenv("OPAL_AUTH_TOKEN", "opal-test-probe")
	for _, endpoint := range []string{
		"http://opal.example.org", "https://user:probe@opal.example.org", "https://opal.example.org?key=probe",
		"https://opal.example.org#probe", "https://opal.example.org/%probe", "/relative",
	} {
		t.Setenv("OPAL_BASE_URL", endpoint)
		var p OpalProvider
		err := p.Init(nil)
		if err == nil || !strings.Contains(err.Error(), "OPAL_BASE_URL") || strings.Contains(err.Error(), "probe") {
			t.Fatal("expected a redacted endpoint diagnostic")
		}
	}
}
