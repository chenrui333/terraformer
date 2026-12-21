package vault

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestVaultImportScope(t *testing.T) {
	var p Provider
	scope := func(address, namespace, token string) string {
		t.Helper()
		t.Setenv("VAULT_NAMESPACE", namespace)
		t.Setenv("VAULT_ADDR", address)
		t.Setenv("VAULT_TOKEN", token)
		if err := p.Init(nil); err != nil {
			t.Fatal(err)
		}
		key, err := p.VerifiedImportScope(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	original := scope("https://vault.example", "one", "fixture")
	if original == scope("https://vault.example", "two", "fixture") ||
		original == scope("https://other.example", "one", "fixture") ||
		original != scope("https://vault.example", "one", "rotated") {
		t.Fatal("ownership must follow Vault address and namespace, not token")
	}
	t.Setenv("VAULT_NAMESPACE", "two")
	if err := p.InitService("policy", false); err != nil {
		t.Fatal(err)
	}
	if p.Service.(*ServiceGenerator).client.Namespace() != "one" || p.GetConfig().GetAttr("namespace").AsString() != "one" {
		t.Fatal("discovery and refresh must use the captured namespace")
	}
	if err := p.InitPlan(nil); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService("policy", false); err != nil || p.Service.(*ServiceGenerator).client != nil || p.token != "" {
		t.Fatal("offline rendering initialized a Vault client or retained credentials")
	}
}

func TestProviderInitClearsStateWhenArgsAndEnvOmitted(t *testing.T) {
	t.Setenv("VAULT_ADDR", "")
	t.Setenv("VAULT_TOKEN", "")
	provider := Provider{
		address: "https://old-vault.example.com",
		token:   "old-token",
	}

	if err := provider.Init(nil); err != nil {
		t.Fatalf("expected Init to succeed: %v", err)
	}
	if provider.address != "" {
		t.Fatalf("address = %q, want empty", provider.address)
	}
	if provider.token != "" {
		t.Fatalf("token = %q, want empty", provider.token)
	}
}

func TestVaultReadOnlyRefresh(t *testing.T) {
	var p Provider
	const marker = "fixture-value"
	if err := p.Init([]string{"https://u:" + marker + "@vault.example.com"}); err == nil || strings.Contains(err.Error(), marker) {
		t.Fatal("URL credentials not safely rejected")
	}
	if err := p.Init([]string{"https://vault.example.com", marker}); err != nil {
		t.Fatal(err)
	}
	cfg := p.GetConfig()
	if !cfg.GetAttr("skip_child_token").True() || cfg.GetAttr("set_namespace_from_token").True() || cfg.GetAttr("token").AsString() != marker {
		t.Fatal("refresh could create a token or switch discovery namespace")
	}
	data := p.GetProviderData()["provider"].(map[string]any)["vault"].(map[string]any)
	if len(data) != 2 || data["skip_child_token"] != true || data["set_namespace_from_token"] != false {
		t.Fatal("generated provider must preserve read-only settings without credentials or address")
	}
	for _, filter := range []string{
		"Name=token;Value=" + marker,
		"Type=vault_approle_auth_backend_role;Name=role_id;Value=" + marker,
		"generic_secret=" + marker,
		"Name=connection_uri;Value=" + marker,
		"Type=vault_rabbitmq_secret_backend;Name=connection_uri;Value=https://user:" + marker + "@example.invalid",
	} {
		if err := p.ValidateFilters([]string{filter}, []string{"approle_auth_backend_role", "rabbitmq_secret_backend"}); err == nil || strings.Contains(err.Error(), marker) {
			t.Fatal("unsafe filter was accepted or echoed")
		}
	}
}

func TestVaultPostConversion(t *testing.T) {
	var p Provider
	r := terraformutils.NewSimpleResource("auth/login/role/app", "app", "vault_approle_auth_backend_role", "vault", nil)
	r.InstanceState.Attributes = map[string]string{"role_id": "fixture-login", "role_name": "app"}
	r.InstanceState.SetTypedAttributes([]byte(`{"role_name":"app","role_id":"fixture-login"}`))
	r.Item = map[string]interface{}{"role_id": "fixture-login", "role_name": "app"}
	backend := terraformutils.NewSimpleResource("sso", "sso", "vault_okta_auth_backend", "vault", nil)
	backend.InstanceState.Attributes["path"] = "sso"
	backend.InstanceState.Attributes["tune.0.token_type"] = "default-service"
	backend.Item = map[string]interface{}{
		"path": "sso", "org_name": "team", "organization": "team", "group": []string{"admin"}, "user": []string{"app"},
		"tune": []any{map[string]any{"token_type": "default-service"}}, "token_type": "default",
	}
	g := &ServiceGenerator{resource: "auth_backend"}
	g.Resources = []terraformutils.Resource{r, backend}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(g.Resources)
	if err != nil || strings.Contains(string(data), "fixture-login") || r.Item["role_name"] != "app" {
		t.Fatal("RoleID was exposed or role configuration lost")
	}
	if len(backend.Item) != 3 || backend.Item["org_name"] != "team" || backend.Item["token_type"] != "default" ||
		backend.InstanceState.Attributes["tune.0.token_type"] != "default-service" {
		t.Fatal("competing Okta membership, organization or tune ownership")
	}
	if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{"approle_auth_backend_role": {r}, "okta_auth_backend": {backend}}); err != nil {
		t.Fatal(err)
	}
}

func TestVaultPlanRejectsUnsafeState(t *testing.T) {
	var p Provider
	for _, tc := range []struct {
		service, id string
		attrs       map[string]string
		raw         string
		item        map[string]interface{}
	}{
		{"approle_auth_backend_role", "auth/login/role/app", nil, `{"role_id":"fixture-secret"}`, nil},
		{"nomad_secret_backend", "nomad", map[string]string{"backend": "nomad", "client_key": "fixture-secret"}, "", map[string]interface{}{"backend": "nomad"}},
		{"aws_secret_backend", "aws", map[string]string{"path": "aws"}, "", map[string]interface{}{"path": "aws", "access_key": "fixture-secret"}},
		{"okta_auth_backend", "sso", map[string]string{"path": "sso"}, "", map[string]interface{}{"path": "sso", "group": []string{"admin"}}},
		{"mount", "sys", map[string]string{"type": "system", "path": "sys"}, "", map[string]interface{}{"path": "sys", "type": "system"}},
		{"okta_auth_backend_group", "auth/sso/groups/team", map[string]string{"path": "sso", "group_name": "team"}, "", nil},
		{"token_auth_backend_role", "auth/token/role/app", map[string]string{"role_name": "app"}, "", nil},
		{"azure_secret_backend_role", "team/roles/app", map[string]string{"role": "app"}, "", nil},
		{"pki_secret_backend_role", "team/pki/roles/app", map[string]string{"backend": "teampki", "name": "app"}, "", nil},
		{"ad_secret_backend_role", "ad/roles/app", map[string]string{"backend": "ad", "role": "app"}, "", nil},
	} {
		t.Run(tc.service, func(t *testing.T) {
			r := terraformutils.NewResource(tc.id, "app", resourceType(tc.service), "vault", tc.attrs, nil, nil)
			if tc.raw != "" && !json.Valid([]byte(tc.raw)) {
				t.Fatal("invalid typed state fixture")
			}
			r.InstanceState.TypedAttributes = []byte(tc.raw)
			r.Item = tc.item
			err := p.ValidateImportPlan(map[string][]terraformutils.Resource{tc.service: {r}})
			if err == nil || strings.Contains(err.Error(), "fixture-secret") {
				t.Fatal("unsafe replay accepted or secret exposed")
			}
			switch tc.service {
			case "mount":
				if !strings.Contains(err.Error(), "system-managed mount") {
					t.Fatalf("wrong rejection reason: %v", err)
				}
			case "approle_auth_backend_role", "nomad_secret_backend", "aws_secret_backend":
				if !strings.Contains(err.Error(), "credential-bearing") {
					t.Fatalf("wrong rejection reason: %v", err)
				}
			}
		})
	}
}

func TestVaultEndpointOverride(t *testing.T) {
	for key, value := range map[string]string{"VAULT_AGENT_ADDR": "https://other.example.test", "VAULT_SRV_LOOKUP": "true"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			var p Provider
			if err := p.Init([]string{"https://vault.example.test", "fixture"}); err != nil {
				t.Fatal(err)
			}
			if err := p.ValidateImport([]string{"policy"}); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("accepted endpoint outside import scope: %v", err)
			}
		})
	}
}

func TestVaultNamespaceOverride(t *testing.T) {
	var p Provider
	t.Setenv("TERRAFORM_VAULT_NAMESPACE_IMPORT", "unrelated")
	if err := p.Init([]string{"https://vault.example.test", "fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := p.ValidateImport([]string{"policy"}); err == nil || !strings.Contains(err.Error(), "TERRAFORM_VAULT_NAMESPACE_IMPORT") {
		t.Fatalf("accepted a different refresh namespace: %v", err)
	}
}

func TestVaultPlanIdentity(t *testing.T) {
	var p Provider
	for _, tc := range []struct {
		name, id, typed string
	}{
		{"namespace", "team", `{"namespace":"different"}`},
		{"wrong path", "team", `{"path":"other"}`},
		{"wrong id", "team", `{"id":"other"}`},
		{"wrong type", "team", `{"type":"pki"}`},
		{"protected", "auth/team", ""},
		{"aliased", "team/../sys", ""},
		{"trailing slash", "team/", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := terraformutils.NewResource(tc.id, "team", "vault_mount", "vault", map[string]string{"path": tc.id, "type": "kv"}, nil, nil)
			r.InstanceState.TypedAttributes = []byte(tc.typed)
			r.Item = map[string]any{"path": tc.id, "type": "kv"}
			if p.ValidateImportPlan(map[string][]terraformutils.Resource{"mount": {r}}) == nil {
				t.Fatal("unsafe mount identity accepted")
			}
		})
	}
}

func TestVaultPlanAuthOwnership(t *testing.T) {
	var p Provider
	mount := func(typ string) terraformutils.Resource {
		r := terraformutils.NewResource("team", "team", typ, "vault", map[string]string{"path": "team"}, nil, nil)
		r.Item = map[string]any{"path": "team"}
		return r
	}
	secret := mount("vault_mount")
	secret.InstanceState.Attributes["type"] = "kv"
	secret.Item["type"] = "kv"
	plan := map[string][]terraformutils.Resource{"mount": {secret}, "github_auth_backend": {mount("vault_github_auth_backend")}}
	if err := p.ValidateImportPlan(plan); err != nil {
		t.Fatalf("separate secret and auth paths must not conflict: %v", err)
	}
	plan["ldap_auth_backend"] = []terraformutils.Resource{mount("vault_ldap_auth_backend")}
	if p.ValidateImportPlan(plan) == nil {
		t.Fatal("multiple owners of auth/team accepted")
	}
}

func TestVaultPolicyDocuments(t *testing.T) {
	var p Provider
	const body = `# ${literal.name} %{literal}`
	r := terraformutils.NewResource("team", "team", "vault_policy", "vault", map[string]string{"name": "team", "policy": body}, nil, nil)
	r.Item = map[string]any{"name": "team", "policy": body}
	g := &ServiceGenerator{}
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if r.Item["policy"] != `# $${literal.name} %%{literal}` || r.InstanceState.Attributes["policy"] != body {
		t.Fatal("policy templates must be literal in configuration and unchanged in state")
	}
	plan := map[string][]terraformutils.Resource{"policy": g.Resources}
	if err := p.ValidateImportPlan(plan); err != nil {
		t.Fatal(err)
	}
	r.Item["name"] = "default"
	if p.ValidateImportPlan(plan) == nil {
		t.Fatal("accepted reserved policy in configuration")
	}
	r.Item["name"] = "team"
	r.InstanceState.Attributes["policy"] = ""
	delete(r.Item, "policy")
	if p.ValidateImportPlan(plan) == nil {
		t.Fatal("published a missing policy after provider refresh")
	}
}

func TestVaultPlanMountOwnership(t *testing.T) {
	var p Provider
	mount := terraformutils.NewResource("team/pki", "team", "vault_mount", "vault", map[string]string{"path": "team/pki", "type": "pki"}, nil, nil)
	mount.Item = map[string]interface{}{"path": "team/pki", "type": "pki"}
	role := terraformutils.NewResource("team/pki/roles/app", "app", "vault_pki_secret_backend_role", "vault", map[string]string{"backend": "team/pki", "name": "app"}, nil, nil)
	plan := map[string][]terraformutils.Resource{"pki_secret_backend": {mount}, "pki_secret_backend_role": {role}}
	if err := p.ValidateImportPlan(plan); err != nil {
		t.Fatal(err)
	}
	plan["mount"] = []terraformutils.Resource{mount}
	if err := p.ValidateImportPlan(plan); err == nil {
		t.Fatal("duplicate mount ownership accepted across services")
	}
}
