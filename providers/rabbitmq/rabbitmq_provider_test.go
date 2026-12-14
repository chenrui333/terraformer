// SPDX-License-Identifier: Apache-2.0

package rabbitmq

import (
	"strings"
	"testing"
)

func TestRabbitMQImportScope(t *testing.T) {
	var p RBTProvider
	scope := func(endpoint, user string) string {
		t.Helper()
		if err := p.Init([]string{endpoint, user, user + "-fixture"}); err != nil {
			t.Fatal(err)
		}
		key, err := p.VerifiedImportScope(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	original := scope("https://one.example", "first")
	if original != scope("https://one.example", "second") || original == scope("https://two.example", "first") {
		t.Fatal("ownership must follow the broker endpoint, not credentials")
	}
}

func TestRabbitMQCredentialBoundaries(t *testing.T) {
	var p RBTProvider
	for service, reason := range map[string]string{"users": "password", "shovels": "URI"} {
		if _, ok := p.GetSupportedService()[service]; ok {
			t.Errorf("wildcard would include %s", service)
		}
		if err := p.InitService("permissions", false); err != nil {
			t.Fatal(err)
		}
		if err := p.InitService(service, false); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("InitService(%q) = %v, want %s diagnostic", service, err, reason)
		}
		if p.GetService() != nil {
			t.Fatal("rejected selection retained a previous generator")
		}
	}

	permissions := PermissionsGenerator{}.createResources(AllPermissions{{User: "worker", Vhost: "jobs"}})
	if got := permissions[0].InstanceState; got.ID != "worker@jobs" || got.Attributes["user"] != "worker" {
		t.Fatal("permissions must retain the external username and vhost identity")
	}
	if _, ok := p.GetResourceConnections()["permissions"]["users"]; ok {
		t.Fatal("permissions must not reference an unexported user")
	}
}

func TestRBTProviderInitRequiresArgs(t *testing.T) {
	provider := RBTProvider{
		endpoint: "https://old.example.com",
		username: "old-user",
		password: "old-password",
	}

	err := provider.Init([]string{"https://rabbitmq.example.com", "guest"})
	if err == nil {
		t.Fatal("expected missing args error")
	}
	if !strings.Contains(err.Error(), "endpoint, username, and password are required") {
		t.Fatalf("Init error = %q, want missing RabbitMQ args", err)
	}
	if provider.endpoint != "" {
		t.Fatalf("endpoint = %q, want empty after failed init", provider.endpoint)
	}
	if provider.username != "" {
		t.Fatalf("username = %q, want empty after failed init", provider.username)
	}
	if provider.password != "" {
		t.Fatalf("password = %q, want empty after failed init", provider.password)
	}
}

func TestRBTProviderInitStoresArgs(t *testing.T) {
	var provider RBTProvider

	if err := provider.Init([]string{"https://rabbitmq.example.com", "guest", "secret"}); err != nil {
		t.Fatalf("expected Init to succeed: %v", err)
	}
	if provider.endpoint != "https://rabbitmq.example.com" {
		t.Fatalf("endpoint = %q, want https://rabbitmq.example.com", provider.endpoint)
	}
	if provider.username != "guest" {
		t.Fatalf("username = %q, want guest", provider.username)
	}
	if provider.password != "secret" {
		t.Fatalf("password = %q, want secret", provider.password)
	}
}
