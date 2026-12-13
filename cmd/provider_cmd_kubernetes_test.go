//go:build !tfm_select || tfm_kubernetes

// SPDX-License-Identifier: Apache-2.0

package cmd

import "testing"

func TestKubernetesProviderCommandRegistration(t *testing.T) {
	provider := newKubernetesProvider()
	if provider.GetName() != "kubernetes" {
		t.Fatalf("provider name = %q, want kubernetes", provider.GetName())
	}

	cmd := importerSubcommand(t, "kubernetes")
	if cmd.PersistentFlags().Lookup("resources") == nil {
		t.Fatal("Kubernetes command missing resources flag")
	}
	if cmd.PersistentFlags().Lookup("filter") == nil {
		t.Fatal("Kubernetes command missing filter flag")
	}
	if cmd.PersistentFlags().Lookup("verbose") == nil {
		t.Fatal("Kubernetes command missing verbose flag")
	}

	if _, ok := providerGenerators()["kubernetes"]; !ok {
		t.Fatal("Kubernetes provider generator is not registered")
	}
}
