//go:build !tfm_select || tfm_launchdarkly

// SPDX-License-Identifier: Apache-2.0

package cmd

import "testing"

func TestLaunchDarklyProviderCommandRegistration(t *testing.T) {
	provider := newLaunchDarklyProvider()
	if provider.GetName() != "launchdarkly" {
		t.Fatalf("provider name = %q, want launchdarkly", provider.GetName())
	}
	if _, ok := provider.GetSupportedService()["featureFlag"]; !ok {
		t.Fatal("LaunchDarkly featureFlag service is not registered")
	}
	if _, ok := provider.GetSupportedService()["project"]; !ok {
		t.Fatal("LaunchDarkly project service is not registered")
	}

	cmd := importerSubcommand(t, "launchdarkly")
	if cmd.PersistentFlags().Lookup("resources") == nil {
		t.Fatal("LaunchDarkly command missing resources flag")
	}
	if cmd.PersistentFlags().Lookup("filter") == nil {
		t.Fatal("LaunchDarkly command missing filter flag")
	}

	if _, ok := providerGenerators()["launchdarkly"]; !ok {
		t.Fatal("LaunchDarkly provider generator is not registered")
	}
}
