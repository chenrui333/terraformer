// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"strings"
	"testing"
)

// The provider plugin refreshes from the cloud that ARM_ENVIRONMENT names, so
// discovery must read the same one.
func TestAzureADUsesTheSelectedCloud(t *testing.T) {
	for _, name := range []string{"ARM_TENANT_ID", "ARM_CLIENT_ID", "ARM_CLIENT_SECRET"} {
		t.Setenv(name, "fixture")
	}
	scopes := map[string]string{}
	for name, want := range map[string]string{
		"": "https://graph.microsoft.com", "public": "https://graph.microsoft.com", "usgovernment": "https://graph.microsoft.us",
		"usgovernmentl5": "https://dod-graph.microsoft.us", "China": "https://microsoftgraph.chinacloudapi.cn",
	} {
		t.Setenv("ARM_ENVIRONMENT", name)
		var p AzureADProvider
		if err := p.Init(nil); err != nil {
			t.Fatal(err)
		}
		if err := p.InitService("user", false); err != nil {
			t.Fatal(err)
		}
		graph, err := p.Service.(*UserServiceGenerator).graphClient(t.Context())
		if err != nil || !strings.HasPrefix(graph.BaseUri, want+"/") {
			t.Errorf("%q: got client %v and %v, want %s", name, graph, err, want)
		}
		scope, err := p.VerifiedImportScope(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if other, ok := scopes[scope]; ok && other != want {
			t.Errorf("%s and %s share one ownership scope", want, other)
		}
		scopes[scope] = want
	}
	t.Setenv("ARM_ENVIRONMENT", "german")
	if err := new(AzureADProvider).Init(nil); err == nil {
		t.Error("accepted an unknown cloud")
	}
	// The plugin prefers this host to the name of a cloud.
	t.Setenv("ARM_ENVIRONMENT", "")
	t.Setenv("ARM_METADATA_HOSTNAME", "management.example.test")
	if err := new(AzureADProvider).Init(nil); err == nil || !strings.Contains(err.Error(), "ARM_METADATA_HOSTNAME") {
		t.Errorf("custom metadata host: got %v", err)
	}
}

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
