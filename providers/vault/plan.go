// SPDX-License-Identifier: Apache-2.0

package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

// These are not safe filter values either: filters are persisted in plans.
func credentialField(service, field string) bool {
	switch strings.TrimSuffix(field, "_wo") {
	case "access_key", "secret_key", "credentials", "client_key", "client_tls_key", "client_secret", "bindpass", "token", "api_token", "oidc_client_secret", "password", "data_json", "connection_uri":
		return true
	case "client_cert":
		return service == "" || service == "nomad_secret_backend" || service == "consul_secret_backend"
	case "role_id":
		return service == "" || service == "approle_auth_backend_role"
	}
	return false
}

func (p *Provider) ValidateFilters(raw, selected []string) error {
	filters, err := terraformutils.ParseFilters(raw)
	if err != nil {
		return err
	}
	if len(filters) == 0 {
		return nil
	}
	allowed := map[string]bool{"": true}
	services := p.GetSupportedService()
	for _, name := range selected {
		if services[name] != nil {
			allowed[name] = true
			allowed[strings.TrimPrefix(resourceType(name), "vault_")] = true
		}
	}
	for _, filter := range filters {
		service := strings.TrimPrefix(filter.ServiceName, "vault_")
		if !allowed[service] {
			return errors.New("vault: filter must name a selected service or its managed resource type")
		}
		field, _, _ := strings.Cut(filter.FieldPath, ".")
		if credentialField(service, field) {
			return errors.New("vault: filter by resource ID instead of credential fields")
		}
	}
	return nil
}

// Both fresh imports and saved plans pass this publication gate. Replay
// bypasses discovery and PostConvertHook, so check both state forms and HCL.
func checkCredentials(service string, r *terraformutils.Resource, typed map[string]json.RawMessage) error {
	if service != "approle_auth_backend_role" && !strings.HasSuffix(service, "_backend") {
		return nil
	}
	blocked := func() error {
		return fmt.Errorf("vault: cannot publish credential-bearing %s; exclude it and regenerate the plan (use mount for secret engine metadata)", service)
	}
	for k, v := range r.InstanceState.Attributes {
		if v != "" && credentialField(service, k) {
			return blocked()
		}
	}
	for k, v := range typed {
		if credentialField(service, k) && string(v) != "null" && string(v) != `""` {
			return blocked()
		}
	}
	for k, v := range r.Item {
		if credentialField(service, k) && v != nil && v != "" {
			return blocked()
		}
	}
	return nil
}

// Legacy plans may have only a flatmap. When typed state is present, it
// cannot point the next provider read at a different object or namespace.
func matchesTyped(typed map[string]json.RawMessage, key, want string) bool {
	raw, ok := typed[key]
	if !ok {
		return true
	}
	var got string
	return json.Unmarshal(raw, &got) == nil && got == want
}

func (p *Provider) ValidateImportPlan(services map[string][]terraformutils.Resource) error {
	supported := p.GetSupportedService()
	mounts := make(map[string]bool)
	authMounts := make(map[string]bool)
	for service, rows := range services {
		g, ok := supported[service].(*ServiceGenerator)
		if !ok {
			return errors.New("vault: unsupported service; regenerate the plan")
		}
		typ := resourceType(service)
		for i := range rows {
			r := &rows[i]
			if r.InstanceInfo == nil || r.InstanceInfo.Type != typ || r.InstanceState == nil {
				return fmt.Errorf("vault: incompatible %s resource; regenerate the plan for %s", service, typ)
			}
			var typed map[string]json.RawMessage
			if raw := r.InstanceState.TypedAttributes; len(raw) != 0 {
				if err := json.Unmarshal(raw, &typed); err != nil {
					return errors.New("vault: invalid typed state; regenerate the plan")
				}
			}
			if err := checkCredentials(service, r, typed); err != nil {
				return err
			}
			id, attrs := r.InstanceState.ID, r.InstanceState.Attributes
			if !validResourcePath(typ, id) || !matchesTyped(typed, "id", id) || attrs["namespace"] != "" ||
				!matchesTyped(typed, "namespace", "") || (r.Item["namespace"] != nil && r.Item["namespace"] != "") {
				return errors.New("vault: invalid resource path or namespace override; regenerate the plan")
			}
			if g.resource == "mount" || g.resource == "secret_backend" || g.resource == "auth_backend" {
				owners := mounts
				if g.resource == "auth_backend" {
					owners = authMounts
					if id == "token" {
						return errors.New("vault: cannot own the token auth mount; regenerate the plan")
					}
				} else {
					engine := g.mountType
					if typ == "vault_mount" {
						engine = attrs["type"]
					}
					if !userMount(id, engine) {
						return errors.New("vault: invalid or system-managed mount; regenerate the plan")
					}
				}
				if owners[id] {
					return errors.New("vault: multiple owners of one mount; regenerate the plan")
				}
				pathKey := "path"
				if service == "nomad_secret_backend" || service == "terraform_cloud_secret_backend" {
					pathKey = "backend"
				}
				if attrs[pathKey] != id || r.Item[pathKey] != id || !matchesTyped(typed, pathKey, id) {
					return errors.New("vault: conflicting mount paths; regenerate the plan")
				}
				owners[id] = true
			}
			switch typ {
			case "vault_mount":
				if (g.mountType != "" && attrs["type"] != g.mountType) || r.Item["type"] != attrs["type"] || !matchesTyped(typed, "type", attrs["type"]) {
					return errors.New("vault: invalid or system-managed mount; regenerate the plan")
				}
			case "vault_policy":
				if reservedPolicy(id) || strings.TrimSpace(id) != id || attrs["name"] != id || r.Item["name"] != id || !matchesTyped(typed, "name", id) {
					return errors.New("vault: reserved or conflicting policy name; regenerate the plan")
				}
				// Sys.GetPolicy returns an empty string on 404 without clearing the ID.
				body, _ := r.Item["policy"].(string)
				if strings.TrimSpace(attrs["policy"]) == "" || strings.TrimSpace(body) == "" {
					return errors.New("vault: missing policy document; regenerate the plan")
				}
			case "vault_okta_auth_backend":
				if r.Item["group"] != nil || r.Item["user"] != nil || (r.Item["org_name"] != nil && r.Item["organization"] != nil) {
					return errors.New("vault: obsolete inline Okta ownership; regenerate the plan")
				}
			case "vault_okta_auth_backend_group":
				if strings.Contains(attrs["path"], "/") || id != attrs["path"]+"/"+attrs["group_name"] {
					return errors.New("vault: expected Okta group ID <mount>/<group>; regenerate the plan")
				}
			case "vault_token_auth_backend_role":
				if id != "auth/token/roles/"+attrs["role_name"] {
					return errors.New("vault: expected token role ID auth/token/roles/<role>; regenerate the plan")
				}
			case "vault_azure_secret_backend_role", "vault_ad_secret_role":
				if id != attrs["backend"]+"/roles/"+attrs["role"] || (typ == "vault_ad_secret_role" && attrs["service_account_name"] == "") {
					return errors.New("vault: incomplete secret role; regenerate the plan")
				}
			case "vault_pki_secret_backend_role":
				if id != attrs["backend"]+"/roles/"+attrs["name"] {
					return errors.New("vault: expected PKI role ID <mount>/roles/<name>; regenerate the plan")
				}
			}
		}
	}
	return nil
}
