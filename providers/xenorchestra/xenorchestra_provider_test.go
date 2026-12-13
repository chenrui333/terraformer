// SPDX-License-Identifier: Apache-2.0

package xenorchestra

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ddelnano/terraform-provider-xenorchestra/client"
)

func TestXenorchestraProviderInitClearsStateOnMissingPassword(t *testing.T) {
	t.Setenv("XOA_TOKEN", "")
	provider := &XenorchestraProvider{}
	t.Setenv("XOA_URL", "https://example.com")
	t.Setenv("XOA_USER", "user")
	t.Setenv("XOA_PASSWORD", "password")

	if err := provider.Init(nil); err != nil {
		t.Fatalf("expected init to succeed: %v", err)
	}
	if provider.url != "https://example.com" || provider.user != "user" || provider.password != "password" {
		t.Fatalf("expected provider state to be initialized, got url=%q user=%q password=%q", provider.url, provider.user, provider.password)
	}

	t.Setenv("XOA_PASSWORD", "")
	if err := provider.Init(nil); err == nil {
		t.Fatal("expected init to fail without XOA_PASSWORD")
	}
	if provider.url != "" || provider.user != "" || provider.password != "" {
		t.Fatalf("expected stale provider state to be cleared, got url=%q user=%q password=%q", provider.url, provider.user, provider.password)
	}
}

func TestXenorchestraProviderDataOmitsCredentials(t *testing.T) {
	t.Setenv("XOA_TOKEN", "")
	t.Setenv("XOA_URL", "https://xoa.example.com")
	t.Setenv("XOA_USER", "xoa-secret-user")
	t.Setenv("XOA_PASSWORD", "xoa-secret-password")
	provider := &XenorchestraProvider{}
	if err := provider.Init(nil); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	rendered := fmt.Sprintf("%#v", provider.GetProviderData())
	for _, secret := range []string{"xoa-secret-user", "xoa-secret-password"} {
		if strings.Contains(rendered, secret) {
			t.Fatalf("provider data contains secret %q: %s", secret, rendered)
		}
	}
	if !strings.Contains(rendered, "https://xoa.example.com") {
		t.Fatalf("provider data missing url: %s", rendered)
	}
}

func TestXenorchestraRejectsConflictingRefreshIdentity(t *testing.T) {
	t.Setenv("XOA_URL", "wss://xoa.example.com")
	t.Setenv("XOA_USER", "user")
	t.Setenv("XOA_PASSWORD", "password")
	t.Setenv("XOA_TOKEN", "different-identity")
	var provider XenorchestraProvider
	if err := provider.Init(nil); err == nil || !strings.Contains(err.Error(), "XOA_TOKEN") {
		t.Fatalf("expected conflicting token diagnostic, got %v", err)
	}
}

func TestXenorchestraACLImportableActions(t *testing.T) {
	resources := (AclGenerator{}).createResources([]client.Acl{
		{Id: "acl-1", Subject: "user", Object: "vm", Action: "viewer"},
		{Id: "acl-2", Subject: "group", Object: "pool", Action: "admin"},
		{Id: "acl-3", Subject: "user", Object: "pool", Action: "operator"},
		{Id: "acl-4", Subject: "user", Object: "vm", Action: "custom"},
		{Id: "acl-5", Object: "vm", Action: "viewer"},
		{Id: "acl-6", Subject: "user", Action: "operator"},
		{Subject: "user", Object: "pool", Action: "admin"},
	})
	var ids []string
	for _, resource := range resources {
		ids = append(ids, resource.InstanceState.ID)
	}
	if got := strings.Join(ids, ","); got != "acl-1,acl-2,acl-3" {
		t.Fatalf("ACL refresh IDs = %s", got)
	}
}

func TestXenorchestraResourceSetRequiresReadableLimits(t *testing.T) {
	limit := client.ResourceSetLimit{Total: 4}
	resources := (ResourceSetGenerator{}).createResources([]client.ResourceSet{
		{Id: "unlimited", Name: "none"},
		{Id: "only-available", Name: "empty", Limits: client.ResourceSetLimits{Cpus: client.ResourceSetLimit{Available: 1}}},
		{Id: "no-name", Limits: client.ResourceSetLimits{Cpus: limit}},
		{Name: "no-id", Limits: client.ResourceSetLimits{Cpus: limit}},
		{Id: "a", Name: "same", Limits: client.ResourceSetLimits{Cpus: limit}},
		{Id: "b", Name: "same", Limits: client.ResourceSetLimits{Memory: limit}},
		{Id: "c", Name: "same", Limits: client.ResourceSetLimits{Disk: limit}},
	})
	var ids []string
	for _, resource := range resources {
		ids = append(ids, resource.InstanceState.ID)
	}
	if got := strings.Join(ids, ","); got != "a,b,c" {
		t.Fatalf("resource set refresh IDs = %s", got)
	}
	if resources[0].ResourceName == resources[1].ResourceName {
		t.Fatal("different resource sets with the same name must have distinct Terraform addresses")
	}
}
