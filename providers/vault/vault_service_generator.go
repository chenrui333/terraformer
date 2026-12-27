package vault

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	vault "github.com/hashicorp/vault/api"
)

type ServiceGenerator struct {
	terraformutils.Service
	client       *vault.Client
	mountType    string
	resource     string
	ownedEngines map[string]bool
}

func (g *ServiceGenerator) setVaultClient(address, token, namespace string) error {
	// Use the same transport settings (including VAULT_DISABLE_REDIRECTS)
	// as the Terraform provider, but never let them substitute another host.
	config := vault.DefaultConfig()
	if config.Error != nil {
		return errors.New("vault: invalid client environment")
	}
	config.AgentAddress = ""
	config.SRVLookup = false
	config.Address = address
	client, err := vault.NewClient(config)
	if err != nil {
		return err
	}
	client.SetToken(token)
	// NewClient may have read a different VAULT_NAMESPACE after Init.
	if namespace == "" {
		client.ClearNamespace()
	} else {
		client.SetNamespace(namespace)
	}
	g.client = client
	return nil
}

// Selectors describe the discovery scope, not necessarily the managed type.
// AD and RabbitMQ configs need unreadable credentials; PKI has no backend type.
func resourceType(service string) string {
	switch service {
	case "ad_secret_backend", "pki_secret_backend", "rabbitmq_secret_backend":
		return "vault_mount"
	case "ad_secret_backend_role":
		return "vault_ad_secret_role"
	default:
		return "vault_" + service
	}
}

var plainLabel = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// Preserve unambiguous legacy labels. Reserve one prefix for encoded IDs so
// neither Terraform's escape sequences nor an underscore join can collide.
func resourceLabel(id, parent, name string) string {
	label := name
	if parent != "" {
		label = parent + "_" + name
	}
	if !strings.Contains(parent, "_") && plainLabel.MatchString(label) && !strings.HasPrefix(label, "vaultid-") {
		return label
	}
	return "vaultid-" + hex.EncodeToString([]byte(id))
}

// Vault's ResponseError includes arbitrary response bodies, including raw
// proxy errors. Keep the HTTP status and operation, not the body, in reports.
func discoveryError(path string, err error) error {
	var response *vault.ResponseError
	if errors.As(err, &response) {
		return &vault.ResponseError{HTTPMethod: response.HTTPMethod, URL: path, StatusCode: response.StatusCode}
	}
	return fmt.Errorf("list vault entities at %s: %w", path, err)
}

func (g *ServiceGenerator) InitResources() error {
	typ := resourceType(g.Name)
	for i := range g.Filter {
		filter := &g.Filter[i]
		filter.ServiceName = strings.TrimPrefix(filter.ServiceName, "vault_")
		if filter.ServiceName == g.Name {
			filter.ServiceName = strings.TrimPrefix(typ, "vault_")
		}
	}
	switch g.resource {
	case "policy":
		return g.createPolicyResources()
	case "mount", "secret_backend", "secret_backend_role":
		mounts, err := g.client.Sys().ListMounts()
		if err != nil {
			return discoveryError("sys/mounts", err)
		}
		for path, mount := range mounts {
			mountPath := strings.TrimSuffix(path, "/")
			if mount == nil || mount.Type == "" || !validVaultPath(mountPath) {
				return errors.New("invalid vault mount listing at sys/mounts")
			}
			if !userMount(mountPath, mount.Type) || g.ownedEngines[mount.Type] || (g.mountType != "" && g.mountType != mount.Type) {
				continue
			}
			if g.resource == "secret_backend_role" {
				if err := g.listEntities(mountPath, mountPath+"/roles", typ); err != nil {
					return err
				}
			} else {
				g.addResource(mountPath, "", mountPath, typ)
			}
		}
		return nil
	case "identity_entity", "identity_group":
		return g.createIdentityResources(typ)
	case "auth_backend", "auth_backend_role", "auth_backend_user", "auth_backend_group":
		return g.createAuthResources(typ)
	default:
		return errors.New("unsupported vault service type")
	}
}

// The Vault SDK joins paths before sending them. Never let a listing redirect
// a subsequent request by cleaning a dot segment or an empty path component.
func validVaultPath(path string) bool {
	return validDirectoryPath(path) && !strings.ContainsAny(path, `\?#%`)
}

// LDAP users and groups keep their directory names, such as DOMAIN\ops or
// "C# 100%". The SDK and provider escape these characters in request paths.
func validDirectoryPath(path string) bool {
	return path != "." && fs.ValidPath(path) && !strings.ContainsAny(path, "\x00\r\n") &&
		!strings.Contains(path, "${") && !strings.HasPrefix(path, "<<")
}

func validResourcePath(typ, path string) bool {
	if typ == "vault_ldap_auth_backend_group" || typ == "vault_ldap_auth_backend_user" {
		return validDirectoryPath(path)
	}
	return validVaultPath(path)
}

func userMount(path, engine string) bool {
	root, _, _ := strings.Cut(path, "/")
	switch root {
	case "sys", "audit", "auth", "identity", "cubbyhole":
		return false
	}
	switch strings.TrimPrefix(engine, "ns_") {
	case "", "system", "identity", "cubbyhole", "token", "agent_registry":
		return false
	}
	return true
}

func (g *ServiceGenerator) createAuthResources(typ string) error {
	backends, err := g.client.Sys().ListAuth()
	if err != nil {
		return discoveryError("sys/auth", err)
	}
	for path, backend := range backends {
		parent := strings.TrimSuffix(path, "/")
		if backend == nil || backend.Type == "" || !validVaultPath(parent) {
			return errors.New("invalid vault mount listing at sys/auth")
		}
		if backend.Type != g.mountType || (parent == "token") != (g.mountType == "token") {
			continue
		}
		entity := "role"
		switch g.resource {
		case "auth_backend":
			g.addResource(parent, "", parent, typ)
			continue
		case "auth_backend_user":
			entity = "users"
		case "auth_backend_group":
			entity = "groups"
		case "auth_backend_role":
			if g.mountType == "token" {
				entity = "roles"
			}
		}
		// These importers split at fixed positions rather than matching the
		// whole mount path. Never silently redirect a nested mount.
		if (g.mountType == "alicloud" || g.mountType == "okta") && strings.Contains(parent, "/") {
			log.Printf("Skipping nested %s mount: the provider cannot parse its import ID", g.mountType)
			g.CountUnread(importreport.ReasonUnsupported, "")
			continue
		}
		if err := g.listEntities(parent, "auth/"+parent+"/"+entity, typ); err != nil {
			return err
		}
	}
	return nil
}

func (g *ServiceGenerator) listEntities(parent, path, typ string) error {
	prefix := path + "/"
	if typ == "vault_okta_auth_backend_group" {
		prefix = parent + "/"
	}
	for _, filter := range g.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable(strings.TrimPrefix(typ, "vault_")) {
			continue
		}
		match := false
		for _, id := range filter.AcceptableValues {
			if name, ok := strings.CutPrefix(id, prefix); ok && validResourcePath(typ, name) && !strings.Contains(name, "/") {
				match = true
				break
			}
		}
		if !match {
			return nil
		}
	}
	s, err := g.client.Logical().List(path)
	if err != nil {
		return discoveryError(path, err)
	}
	// Vault's logical.ListResponse omits keys for an empty collection.
	// The SDK can also return a non-nil secret for a warning-only 404.
	if s == nil || len(s.Data) == 0 {
		return nil
	}
	keys, ok := s.Data["keys"].([]interface{})
	if !ok {
		return fmt.Errorf("invalid vault listing at %s: expected keys", path)
	}
	for _, key := range keys {
		name, ok := key.(string)
		if !ok || !validResourcePath(typ, name) || strings.Contains(name, "/") {
			return fmt.Errorf("invalid vault entity name at %s", path)
		}
		g.addResource(prefix+name, parent, name, typ)
	}
	return nil
}

// Vault names an entity it creates during login after the accessor's hash.
var loginEntity = regexp.MustCompile(`^entity_[0-9a-f]{8}$`)

// Identity objects are addressed by their immutable ID, since both kinds can
// be renamed. The policies and members stay with the entity or group itself.
func (g *ServiceGenerator) createIdentityResources(typ string) error {
	path := "identity/" + strings.TrimPrefix(g.resource, "identity_") + "/id"
	s, err := g.client.Logical().List(path)
	if err != nil {
		return discoveryError(path, err)
	}
	if s == nil || len(s.Data) == 0 {
		return nil
	}
	keys, ok := s.Data["keys"].([]any)
	if !ok {
		return fmt.Errorf("invalid vault listing at %s: expected keys", path)
	}
	details, _ := s.Data["key_info"].(map[string]any)
	for _, key := range keys {
		id, ok := key.(string)
		if !ok || !validVaultPath(id) || strings.Contains(id, "/") {
			return fmt.Errorf("invalid vault identity ID at %s", path)
		}
		info, _ := details[id].(map[string]any)
		name, _ := info["name"].(string)
		if g.resource == "identity_entity" && loginEntity.MatchString(name) && !g.selectedID(typ, id) {
			continue
		}
		g.addResource(id, "", id, typ)
	}
	return nil
}

func (g *ServiceGenerator) selectedID(typ, id string) bool {
	for _, filter := range g.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable(strings.TrimPrefix(typ, "vault_")) && slices.Contains(filter.AcceptableValues, id) {
			return true
		}
	}
	return false
}

func (g *ServiceGenerator) addResource(id, parent, name, typ string) {
	r := terraformutils.NewSimpleResource(id, resourceLabel(id, parent, name), typ, g.ProviderName, nil)
	// Azure reads the full path but does not parse the backend and role.
	switch typ {
	case "vault_azure_secret_backend_role":
		r.InstanceState.Attributes["backend"] = parent
		r.InstanceState.Attributes["role"] = name
	case "vault_gcp_auth_backend_role":
		// Vault omits empty constraints. Read leaves the prior sets in
		// place, so null would plan unknown values on every refresh.
		for _, field := range []string{"bound_instance_groups", "bound_labels", "bound_regions", "bound_zones", "bound_service_accounts"} {
			r.InstanceState.Attributes[field+".#"] = "0"
		}
	case "vault_ssh_secret_backend_role":
		// An extension such as permit-pty has an empty value.
		r.AllowEmptyValues = []string{`^default_(extensions|critical_options)\.`}
	case "vault_rabbitmq_secret_backend_role":
		// An empty pattern grants nothing, but the provider requires all three.
		r.AllowEmptyValues = []string{`^vhost(_topic)?\.`}
	}
	g.Resources = append(g.Resources, r)
}

func reservedPolicy(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "root", "response-wrapping", "control-group", "default", "default-ceiling":
		return true
	}
	return false
}

func (g *ServiceGenerator) createPolicyResources() error {
	policies, err := g.client.Sys().ListPolicies()
	if err != nil {
		return discoveryError("sys/policies/acl", err)
	}
	for _, policy := range policies {
		if reservedPolicy(policy) {
			continue
		}
		if !validVaultPath(policy) || strings.TrimSpace(policy) != policy {
			return errors.New("invalid vault policy name at sys/policies/acl")
		}
		g.addResource(policy, "", policy, "vault_policy")
	}
	return nil
}

func (g *ServiceGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	for _, resource := range g.Resources {
		// Vault returns effective tune defaults, not the authored object.
		// This optional+computed attribute requires every nested field and
		// conflicts with top-level token settings. Retain it only in state.
		if g.resource == "auth_backend" {
			delete(resource.Item, "tune")
		}
		switch resource.InstanceInfo.Type {
		case "vault_approle_auth_backend_role":
			// The optional, computed RoleID may itself be a login credential.
			// The subsequent typed conversion rebuilds state from the flatmap.
			delete(resource.Item, "role_id")
			delete(resource.InstanceState.Attributes, "role_id")
			resource.InstanceState.TypedAttributes = nil
		case "vault_identity_group":
			// Logins maintain the members of an external group.
			if resource.InstanceState.Attributes["type"] == "external" {
				delete(resource.Item, "member_entity_ids")
				delete(resource.Item, "member_group_ids")
			}
		case "vault_okta_auth_backend":
			// Both are optional+computed. Leave membership out of configuration
			// so the parent cannot also manage standalone group mappings.
			delete(resource.Item, "group")
			delete(resource.Item, "user")
			if resource.Item["org_name"] != nil {
				delete(resource.Item, "organization")
			}
		case "vault_token_auth_backend_role":
			// The provider declares these mutually exclusive, but zero is
			// the API's representation for an unused duration.
			for _, field := range []string{"token_ttl", "token_period"} {
				if resource.InstanceState.Attributes[field] == "0" {
					delete(resource.Item, field)
				}
			}
		case "vault_ldap_auth_backend_group":
			if policies, ok := resource.Item["policies"]; ok {
				var strPolicies []string
				for _, policy := range policies.([]interface{}) {
					strPolicies = append(strPolicies, policy.(string))
				}
				sort.Strings(strPolicies)
				resource.Item["policies"] = strPolicies
			}
		}
	}
	return nil
}
