// SPDX-License-Identifier: Apache-2.0

package vault

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	vaultapi "github.com/hashicorp/vault/api"
)

func TestCreateSecretBackendRoleResourcesReturnsListError(t *testing.T) {
	generator := newVaultTestGenerator(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/sys/mounts":
			writeVaultMounts(t, w, "aws/", "aws")
		default:
			http.Error(w, "list failed", http.StatusServiceUnavailable)
		}
	})
	generator.mountType = "aws"
	generator.resource = "secret_backend_role"
	generator.Name = "aws_secret_backend_role"

	err := generator.InitResources()
	var failure *vaultapi.ResponseError
	if !errors.As(err, &failure) || failure.StatusCode != http.StatusServiceUnavailable || !strings.Contains(err.Error(), "aws/roles") || strings.Contains(err.Error(), "list failed") {
		t.Fatalf("error = %q, want wrapped secret backend role list error", err)
	}
}

func TestCreateAuthBackendEntityResourcesReturnsListError(t *testing.T) {
	generator := newVaultTestGenerator(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/sys/auth":
			writeVaultMounts(t, w, "approle/", "approle")
		default:
			http.Error(w, "list failed", http.StatusServiceUnavailable)
		}
	})
	generator.mountType = "approle"
	generator.resource = "auth_backend_role"
	generator.Name = "approle_auth_backend_role"

	err := generator.InitResources()
	var failure *vaultapi.ResponseError
	if !errors.As(err, &failure) || failure.StatusCode != http.StatusServiceUnavailable || !strings.Contains(err.Error(), "auth/approle/role") {
		t.Fatalf("error = %q, want wrapped auth backend entity list error", err)
	}
}

func TestVaultMountOwnership(t *testing.T) {
	mounts := `{"data":{
		"sys/":{"type":"system"},"identity/":{"type":"ns_identity"},
		"cubbyhole/":{"type":"cubbyhole"},"agent-registry/":{"type":"agent_registry"},
		"team/pki/":{"type":"pki"},"unselected/":{"type":"pki"},
		"ad/":{"type":"ad"},"rabbit/":{"type":"rabbitmq"},"secret/":{"type":"kv"},
		"cloud/":{"type":"terraform"},"aws/":{"type":"aws"}
	}}`
	p := vaultFixture(t, map[string]string{"/v1/sys/mounts": mounts})
	services := []string{"mount", "pki_secret_backend", "ad_secret_backend", "rabbitmq_secret_backend", "terraform_cloud_secret_backend", "aws_secret_backend"}
	if err := p.ValidateImport(services); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"mount":                          "vault_mount:secret",
		"pki_secret_backend":             "vault_mount:team/pki",
		"ad_secret_backend":              "vault_mount:ad",
		"rabbitmq_secret_backend":        "vault_mount:rabbit",
		"terraform_cloud_secret_backend": "vault_terraform_cloud_secret_backend:cloud",
		"aws_secret_backend":             "vault_aws_secret_backend:aws",
	}
	for _, service := range services {
		rows := discover(t, p, service, "vault_pki_secret_backend=team/pki")
		if len(rows) != 1 || rows[0].InstanceInfo.Type+":"+rows[0].InstanceState.ID != want[service] {
			t.Errorf("wrong owner for %s: %v", service, rows)
		}
	}
	if err := p.ValidateImport([]string{"mount"}); err != nil {
		t.Fatal(err)
	}
	rows := discover(t, p, "mount", "mount=team/pki")
	if len(rows) != 1 || rows[0].InstanceState.ID != "team/pki" {
		t.Fatalf("mount alone did not retain nested PKI: %v", rows)
	}
}

func TestVaultRoleDiscovery(t *testing.T) {
	for _, tc := range []struct {
		service, engine, mount, list, typ, id, filter string
	}{
		{"ad_secret_backend_role", "ad", "team/ad", "team/ad/roles", "vault_ad_secret_role", "team/ad/roles/app", "ad_secret_backend_role=team/ad/roles/app"},
		{"ad_secret_backend_role", "ad", "team/ad", "team/ad/roles", "vault_ad_secret_role", "team/ad/roles/app", "Type=vault_ad_secret_role;Name=id;Value=team/ad/roles/app"},
		{"pki_secret_backend_role", "pki", "team/pki", "team/pki/roles", "vault_pki_secret_backend_role", "team/pki/roles/app", "pki_secret_backend_role=team/pki/roles/app"},
		{"azure_secret_backend_role", "azure", "custom", "custom/roles", "vault_azure_secret_backend_role", "custom/roles/app", "azure_secret_backend_role=custom/roles/app"},
		{"approle_auth_backend_role", "approle", "team/login", "auth/team/login/role", "vault_approle_auth_backend_role", "auth/team/login/role/app", "approle_auth_backend_role=auth/team/login/role/app"},
		{"token_auth_backend_role", "token", "token", "auth/token/roles", "vault_token_auth_backend_role", "auth/token/roles/app", "token_auth_backend_role=auth/token/roles/app"},
		{"okta_auth_backend_group", "okta", "sso", "auth/sso/groups", "vault_okta_auth_backend_group", "sso/app", "okta_auth_backend_group=sso/app"},
	} {
		t.Run(tc.service, func(t *testing.T) {
			index := "/v1/sys/mounts"
			if strings.Contains(tc.service, "_auth_") {
				index = "/v1/sys/auth"
			}
			p := vaultFixture(t, map[string]string{
				index:            `{"data":{"` + tc.mount + `/":{"type":"` + tc.engine + `"},"unrelated/":{"type":"` + tc.engine + `"}}}`,
				"/v1/" + tc.list: `{"data":{"keys":["app","other"]}}`,
			})
			if err := p.ValidateFilters([]string{tc.filter}, []string{tc.service}); err != nil {
				t.Fatal(err)
			}
			rows := discover(t, p, tc.service, tc.filter)
			if len(rows) != 1 || rows[0].InstanceInfo.Type != tc.typ || rows[0].InstanceState.ID != tc.id {
				t.Fatalf("want %s %s, got %v", tc.typ, tc.id, rows)
			}
			if attrs := rows[0].InstanceState.Attributes; tc.engine == "azure" && (attrs["backend"] != tc.mount || attrs["role"] != "app") {
				t.Fatalf("missing Azure refresh inputs: %v", attrs)
			}
		})
	}
}

func TestVaultIdentityDiscovery(t *testing.T) {
	const human, login = "11111111-0000-4000-8000-000000000001", "11111111-0000-4000-8000-000000000002"
	p := vaultFixture(t, map[string]string{
		"/v1/identity/entity/id": `{"data":{"keys":["` + human + `","` + login + `"],"key_info":{"` + human + `":{"name":"deployer"},"` + login + `":{"name":"entity_0a1b2c3d"}}}}`,
		"/v1/identity/group/id":  `{"data":{"keys":["` + login + `"],"key_info":{"` + login + `":{"name":"entity_0a1b2c3d"}}}}`,
	})
	for _, tc := range []struct{ service, filter, want string }{
		{"identity_entity", "", human},
		{"identity_entity", "identity_entity=" + login, login},
		{"identity_group", "", login},
	} {
		var filters []string
		if tc.filter != "" {
			filters = append(filters, tc.filter)
		}
		rows := discover(t, p, tc.service, filters...)
		if len(rows) != 1 || rows[0].InstanceState.ID != tc.want || rows[0].InstanceInfo.Type != "vault_"+tc.service {
			t.Errorf("%s %q: got %v, want %s", tc.service, tc.filter, rows, tc.want)
		}
	}
}

func TestVaultExternalGroupMembers(t *testing.T) {
	for typ, kept := range map[string]bool{"internal": true, "external": false} {
		r := terraformutils.NewSimpleResource("group", "group", "vault_identity_group", "vault", nil)
		r.InstanceState.Attributes["type"] = typ
		r.Item = map[string]any{"type": typ, "policies": []any{"read"}, "member_entity_ids": []any{"entity"}}
		g := &ServiceGenerator{resource: "identity_group"}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if _, ok := r.Item["member_entity_ids"]; ok != kept || r.Item["policies"] == nil {
			t.Errorf("%s group: %v", typ, r.Item)
		}
	}
}

func TestVaultEmptyRoleListingPreservesOtherMounts(t *testing.T) {
	p := vaultFixture(t, map[string]string{
		"/v1/sys/mounts":   `{"data":{"empty/":{"type":"pki"},"issuer/":{"type":"pki"}}}`,
		"/v1/empty/roles":  `{"data":{}}`,
		"/v1/issuer/roles": `{"data":{"keys":["web"]}}`,
	})
	rows := discover(t, p, "pki_secret_backend_role")
	if len(rows) != 1 || rows[0].InstanceState.ID != "issuer/roles/web" {
		t.Fatalf("lost populated mount alongside empty role list: %v", rows)
	}
}

func TestVaultMalformedRoleListingFails(t *testing.T) {
	p := vaultFixture(t, map[string]string{
		"/v1/sys/auth":        `{"data":{"login/":{"type":"approle"}}}`,
		"/v1/auth/login/role": `{"data":{"keys":"not-an-array"}}`,
	})
	if err := p.InitService("approle_auth_backend_role", false); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.InitResources(); err == nil || !strings.Contains(err.Error(), "expected keys") {
		t.Fatalf("expected a malformed-list error, got %v", err)
	}
}

func TestVaultLDAPDirectoryNames(t *testing.T) {
	for _, entity := range []string{"group", "user"} {
		service, list := "ldap_auth_backend_"+entity, "auth/ldap/"+entity+"s"
		p := vaultFixture(t, map[string]string{
			"/v1/sys/auth": `{"data":{"ldap/":{"type":"ldap"}}}`,
			"/v1/" + list:  `{"data":{"keys":["DOMAIN\\ops","C# 100%","readers"]}}`,
		})
		rows := discover(t, p, service)
		if len(rows) != 3 || rows[0].InstanceState.ID != list+`/DOMAIN\ops` || rows[1].InstanceState.ID != list+"/C# 100%" {
			t.Fatalf("lost %s names: %v", entity, rows)
		}
		if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{service: rows}); err != nil {
			t.Fatal(err)
		}
		if rows := discover(t, p, service, service+"="+list+`/DOMAIN\ops`); len(rows) != 1 {
			t.Fatalf("filter lost %s name: %v", entity, rows)
		}
	}
}

func TestVaultUnsafeDiscoveryPaths(t *testing.T) {
	for _, tc := range []struct {
		service, index, result string
	}{
		{"policy", "/v1/sys/policies/acl", `{"keys":["../../../auth/token/lookup-self"]}`},
		{"pki_secret_backend_role", "/v1/sys/mounts", `{"a/../auth/token/":{"type":"pki"}}`},
		{"approle_auth_backend_role", "/v1/sys/auth", `{"../secret/data/":{"type":"approle"}}`},
		{"mount", "/v1/sys/mounts", `{"team//secrets/":{"type":"kv"}}`},
		{"mount", "/v1/sys/mounts", `{"team/%2e%2e/":{"type":"kv"}}`},
		{"ldap_auth_backend_group", "/v1/sys/auth", `{"team/%2e%2e/":{"type":"ldap"}}`},
	} {
		t.Run(tc.service, func(t *testing.T) {
			p := vaultFixture(t, map[string]string{tc.index: `{"data":` + tc.result + `}`})
			if err := p.InitService(tc.service, false); err != nil {
				t.Fatal(err)
			}
			if err := p.Service.InitResources(); err == nil {
				t.Fatal("accepted a path that can escape the listed collection")
			}
		})
	}
}

func TestVaultNoProtectedChildRequests(t *testing.T) {
	p := vaultFixture(t, map[string]string{
		"/v1/sys/mounts": `{"data":{"sys/":{"type":"aws"},"auth/token/":{"type":"aws"},"team/":{"type":"aws"}}}`,
		"/v1/sys/auth":   `{"data":{"token/":{"type":"approle"},"extra/":{"type":"token"}}}`,
	})
	for _, service := range []string{"token_auth_backend_role", "approle_auth_backend_role", "aws_secret_backend_role"} {
		if rows := discover(t, p, service, "aws_secret_backend_role=team/roles/app/credentials"); len(rows) != 0 {
			t.Fatalf("unexpected protected children for %s", service)
		}
	}
}

func TestVaultRoleAddresses(t *testing.T) {
	p := vaultFixture(t, map[string]string{
		"/v1/sys/mounts":  `{"data":{"ops/":{"type":"pki"},"ops_a/":{"type":"pki"},"ops/a/":{"type":"pki"},"opsa/":{"type":"pki"}}}`,
		"/v1/ops/roles":   `{"data":{"keys":["a_b","app.a","app-002E-a"]}}`,
		"/v1/ops_a/roles": `{"data":{"keys":["b"]}}`,
		"/v1/ops/a/roles": `{"data":{"keys":["b"]}}`,
		"/v1/opsa/roles":  `{"data":{"keys":["b"]}}`,
	})
	rows := discover(t, p, "pki_secret_backend_role")
	addresses := make(map[string]string)
	for _, r := range rows {
		if prior, ok := addresses[r.ResourceName]; ok {
			t.Fatalf("%s and %s collide at %s", prior, r.InstanceState.ID, r.ResourceName)
		}
		addresses[r.ResourceName] = r.InstanceState.ID
	}
	if len(addresses) != 6 || addresses["tfer--ops_a_b"] != "ops/roles/a_b" {
		t.Fatalf("lost identities or renamed unambiguous legacy address: %v", addresses)
	}
}

func TestVaultUnsupportedAndReservedInventory(t *testing.T) {
	p := vaultFixture(t, map[string]string{
		"/v1/sys/policies/acl": `{"data":{"keys":["default","root"," ROOT ","Default","control-group","response-wrapping","default-ceiling","team"]}}`,
		"/v1/sys/auth":         `{"data":{"team/okta/":{"type":"okta"},"team/alicloud/":{"type":"alicloud"}}}`,
	})
	for _, name := range []string{"generic_secret", "cert_auth_backend_role", "okta_auth_backend_user"} {
		if p.ValidateImport([]string{name}) == nil || p.InitService(name, false) == nil {
			t.Errorf("accepted unsafe inventory: %s", name)
		}
	}
	for _, name := range []string{"okta_auth_backend_group", "alicloud_auth_backend_role"} {
		if rows := discover(t, p, name); len(rows) != 0 {
			t.Errorf("unrepresentable nested mount: %v", rows)
		}
	}
	if rows := discover(t, p, "policy"); len(rows) != 1 || rows[0].InstanceState.ID != "team" {
		t.Fatalf("wrong policy inventory: %v", rows)
	}
}

func vaultFixture(t *testing.T, paths map[string]string) *Provider {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := paths[r.URL.Path]
		if !ok || (r.Method != "GET" && r.Method != "LIST") {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(data))
	}))
	t.Cleanup(server.Close)
	p := &Provider{}
	if err := p.Init([]string{server.URL, "fixture"}); err != nil {
		t.Fatal(err)
	}
	return p
}

func discover(t *testing.T, p *Provider, name string, filters ...string) []terraformutils.Resource {
	t.Helper()
	if err := p.InitService(name, false); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.InitResources(); err != nil {
		t.Fatal(err)
	}
	p.Service.InitialCleanup()
	return p.Service.GetResources()
}

func newVaultTestGenerator(t *testing.T, handler http.HandlerFunc) *ServiceGenerator {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	client, err := vaultapi.NewClient(&vaultapi.Config{Address: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return &ServiceGenerator{client: client}
}

func writeVaultMounts(t *testing.T, w http.ResponseWriter, mountPath, mountType string) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]interface{}{
		"data": map[string]interface{}{
			mountPath: map[string]interface{}{
				"type": mountType,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
}
