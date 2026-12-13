//go:build !tfm_select || tfm_cloudflare

// SPDX-License-Identifier: Apache-2.0

package cmd

import "testing"

func TestCloudflareProviderCommandRegistration(t *testing.T) {
	provider := newCloudflareProvider()
	if provider.GetName() != "cloudflare" {
		t.Fatalf("provider name = %q, want cloudflare", provider.GetName())
	}
	if _, ok := provider.GetSupportedService()["access"]; !ok {
		t.Fatal("Cloudflare access service is not registered")
	}
	if _, ok := provider.GetSupportedService()["settings"]; !ok {
		t.Fatal("Cloudflare settings service is not registered")
	}

	cmd := importerSubcommand(t, "cloudflare")
	if cmd.PersistentFlags().Lookup("resources") == nil {
		t.Fatal("Cloudflare command missing resources flag")
	}
	if cmd.PersistentFlags().Lookup("filter") == nil {
		t.Fatal("Cloudflare command missing filter flag")
	}

	if _, ok := providerGenerators()["cloudflare"]; !ok {
		t.Fatal("Cloudflare provider generator is not registered")
	}
}
