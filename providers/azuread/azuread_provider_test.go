// SPDX-License-Identifier: Apache-2.0

package azuread

import "testing"

func TestAzureADImportScope(t *testing.T) {
	var p AzureADProvider
	scope := func(tenant, client string) string {
		t.Helper()
		t.Setenv("ARM_TENANT_ID", tenant)
		t.Setenv("ARM_CLIENT_ID", client)
		t.Setenv("ARM_CLIENT_SECRET", client+"-fixture")
		if err := p.Init(nil); err != nil {
			t.Fatal(err)
		}
		key, err := p.VerifiedImportScope(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	original := scope("tenant", "first")
	if original != scope("tenant", "second") || original == scope("other", "first") {
		t.Fatal("ownership must follow tenant, not client credentials")
	}
	t.Setenv("ARM_CLIENT_SECRET", "")
	if err := p.InitPlan([]string{""}); err != nil || p.clientSecret != "" {
		t.Fatal("offline rendering required or retained credentials")
	}
}

func TestAzureADProviderInitClearsStateOnMissingClientSecret(t *testing.T) {
	provider := &AzureADProvider{}
	t.Setenv("ARM_TENANT_ID", "tenant")
	t.Setenv("ARM_CLIENT_ID", "client")
	t.Setenv("ARM_CLIENT_SECRET", "secret")

	if err := provider.Init(nil); err != nil {
		t.Fatalf("expected init to succeed: %v", err)
	}
	if provider.tenantID != "tenant" || provider.clientID != "client" || provider.clientSecret != "secret" {
		t.Fatalf("expected provider state to be initialized, got tenantID=%q clientID=%q clientSecret=%q", provider.tenantID, provider.clientID, provider.clientSecret)
	}

	t.Setenv("ARM_CLIENT_SECRET", "")
	if err := provider.Init(nil); err == nil {
		t.Fatal("expected init to fail without ARM_CLIENT_SECRET")
	}
	if provider.tenantID != "" || provider.clientID != "" || provider.clientSecret != "" {
		t.Fatalf("expected stale provider state to be cleared, got tenantID=%q clientID=%q clientSecret=%q", provider.tenantID, provider.clientID, provider.clientSecret)
	}
}
