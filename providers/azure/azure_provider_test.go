// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
)

func TestAzureImportScope(t *testing.T) {
	p := &AzureProvider{}
	t.Setenv("ARM_SUBSCRIPTION_ID", "sub")
	t.Setenv("ARM_ENVIRONMENT", "AzurePublicCloud")
	t.Setenv("ARM_METADATA_HOSTNAME", "")
	t.Setenv("ARM_AUXILIARY_TENANT_IDS", "")
	t.Setenv("ARM_TENANT_ID", "tenant")
	t.Setenv("ARM_CLIENT_ID", "client")
	t.Setenv("ARM_CLIENT_SECRET", "fixture")
	t.Setenv("ARM_CLIENT_CERTIFICATE_PATH", "")
	if err := p.Init([]string{"group"}); err != nil {
		t.Fatal(err)
	}
	scope := func() string {
		t.Helper()
		key, err := p.VerifiedImportScope(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	original := scope()
	t.Setenv("ARM_SUBSCRIPTION_ID", "different")
	if scope() != original {
		t.Fatal("an environment change retargeted an initialized provider")
	}
	for _, tc := range []struct {
		key, value string
		same       bool
	}{
		{"ARM_SUBSCRIPTION_ID", "different", false},
		{"ARM_ENVIRONMENT", "china", false},
		{"ARM_TENANT_ID", "different", false},
		{"ARM_ENVIRONMENT", "public", true},
		{"ARM_CLIENT_SECRET", "rotated", true},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			t.Setenv("ARM_SUBSCRIPTION_ID", "sub")
			t.Setenv(tc.key, tc.value)
			if err := p.Init([]string{"group"}); err != nil {
				t.Fatal(err)
			}
			if (scope() == original) != tc.same {
				t.Fatal("incorrect subscription, tenant or cloud boundary")
			}
		})
	}
	t.Setenv("ARM_SUBSCRIPTION_ID", "")
	t.Setenv("ARM_METADATA_HOSTNAME", "not-a-host")
	t.Setenv("ARM_CLIENT_CERTIFICATE_PATH", "missing.pem")
	if err := p.InitPlan([]string{"group"}); err != nil {
		t.Fatalf("offline rendering attempted discovery: %v", err)
	}
	if _, err := p.VerifiedImportScope(t.Context()); err == nil || p.credential != nil {
		t.Fatal("renderer retained the previous subscription or credentials")
	}
}

func TestAzureCustomCloudImportScope(t *testing.T) {
	p := AzureProvider{
		config:        providerConfig{SubscriptionID: "sub", Environment: "stack", MetadataHost: "metadata.example"},
		clientOptions: &arm.ClientOptions{},
	}
	scope := func(endpoint string) string {
		t.Helper()
		p.clientOptions.Cloud.Services = map[cloud.ServiceName]cloud.ServiceConfiguration{
			cloud.ResourceManager: {Endpoint: endpoint},
		}
		key, err := p.VerifiedImportScope(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	if scope("https://arm.one.example") == scope("https://arm.two.example") {
		t.Fatal("custom cloud deployments sharing a metadata host and subscription must remain isolated")
	}
}

func TestAzureProviderInitRequiresResourceGroupArg(t *testing.T) {
	provider := AzureProvider{
		config: providerConfig{
			SubscriptionID: "old-subscription",
		},
		resourceGroup: "old-resource-group",
	}

	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected missing resource group arg error")
	}
	if !strings.Contains(err.Error(), "expected 1 init arg") {
		t.Fatalf("Init error = %q, want missing resource group arg", err)
	}
	if provider.resourceGroup != "" {
		t.Fatalf("resourceGroup = %q, want empty after failed init", provider.resourceGroup)
	}
	if provider.config.SubscriptionID != "" {
		t.Fatalf("SubscriptionID = %q, want empty after failed init", provider.config.SubscriptionID)
	}
}

func TestAzureProviderInitClearsStateOnLaterInitError(t *testing.T) {
	t.Setenv("ARM_SUBSCRIPTION_ID", "subscription-id")
	t.Setenv("ARM_CLIENT_ID", "client-id")
	t.Setenv("ARM_TENANT_ID", "tenant-id")
	t.Setenv("ARM_CLIENT_CERTIFICATE_PATH", t.TempDir()+"/missing.pem")

	provider := AzureProvider{
		config: providerConfig{
			SubscriptionID:       "old-subscription",
			UseClientCertificate: true,
		},
		credential:    &stubTokenCredential{},
		clientOptions: &arm.ClientOptions{},
		resourceGroup: "old-resource-group",
	}

	err := provider.Init([]string{"resource-group"})
	if err == nil {
		t.Fatal("expected client certificate error")
	}
	if !strings.Contains(err.Error(), "reading client certificate") {
		t.Fatalf("Init error = %q, want client certificate read error", err)
	}
	if provider.resourceGroup != "" {
		t.Fatalf("resourceGroup = %q, want empty after failed init", provider.resourceGroup)
	}
	if provider.config.SubscriptionID != "" {
		t.Fatalf("SubscriptionID = %q, want empty after failed init", provider.config.SubscriptionID)
	}
	if provider.config.UseClientCertificate {
		t.Fatal("UseClientCertificate = true, want false after failed init")
	}
	if provider.credential != nil {
		t.Fatalf("credential = %T, want nil after failed init", provider.credential)
	}
	if provider.clientOptions != nil {
		t.Fatal("clientOptions should be nil after failed init")
	}
}

func TestAzureProviderDataFeaturesBlock(t *testing.T) {
	tests := []struct {
		version      string
		wantFeatures bool
	}{
		{"~> 4.1.0", true},
		{"~> 2.0.0", true},
		{"~> 1.44.0", false},
		{"", true},
	}
	for _, tt := range tests {
		data := azureProviderData("azurerm", tt.version)
		block, ok := data["provider"].(map[string]interface{})["azurerm"].(map[string]interface{})
		if !ok {
			t.Fatalf("version %q: provider data = %#v, want azurerm block", tt.version, data)
		}
		if _, got := block["features"].(map[string]interface{}); got != tt.wantFeatures {
			t.Errorf("version %q: azurerm block = %#v, want features=%v", tt.version, block, tt.wantFeatures)
		}
		if _, ok := block["version"]; ok {
			t.Errorf("version %q: azurerm block = %#v, want no in-block version", tt.version, block)
		}
	}
}

// A replay knows the version of its plan, also without a plugin.
func TestAzureProviderDataOfSavedVersion(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	for version, want := range map[string]bool{"~> 1.36.0": false, "~> 4.1.0": true, "": true} {
		block := (&AzureProvider{}).GetProviderData(version)["provider"].(map[string]interface{})["azurerm"].(map[string]interface{})
		if _, got := block["features"]; got != want {
			t.Errorf("version %q: features = %v", version, got)
		}
	}
}
