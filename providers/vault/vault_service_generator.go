package vault

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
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
	client, err := vault.NewClient(&vault.Config{Address: address})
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
			if !userMount(mount.Type) || g.ownedEngines[mount.Type] || (g.mountType != "" && g.mountType != mount.Type) {
				continue
			}
			mountPath := strings.TrimSuffix(path, "/")
			if g.resource == "secret_backend_role" {
				if err := g.listEntities(mountPath, mountPath+"/roles", typ); err != nil {
					return err
				}
			} else {
				g.addResource(mountPath, "", mountPath, typ)
			}
		}
		return nil
	case "auth_backend", "auth_backend_role", "auth_backend_user", "auth_backend_group":
		return g.createAuthResources(typ)
	default:
		return errors.New("unsupported vault service type")
	}
}

func userMount(engine string) bool {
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
		if backend.Type != g.mountType {
			continue
		}
		parent := strings.TrimSuffix(path, "/")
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
			if strings.HasPrefix(id, prefix) {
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
		if !ok || name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			return fmt.Errorf("invalid vault entity name at %s", path)
		}
		g.addResource(prefix+name, parent, name, typ)
	}
	return nil
}

func (g *ServiceGenerator) addResource(id, parent, name, typ string) {
	r := terraformutils.NewSimpleResource(id, resourceLabel(id, parent, name), typ, g.ProviderName, nil)
	// Azure reads the full path but does not parse the backend and role.
	if typ == "vault_azure_secret_backend_role" {
		r.InstanceState.Attributes["backend"] = parent
		r.InstanceState.Attributes["role"] = name
	}
	g.Resources = append(g.Resources, r)
}

func reservedPolicy(name string) bool {
	switch name {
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
		g.addResource(policy, "", policy, "vault_policy")
	}
	return nil
}

func (g *ServiceGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "vault_approle_auth_backend_role":
			// The optional, computed RoleID may itself be a login credential.
			// The subsequent typed conversion rebuilds state from the flatmap.
			delete(resource.Item, "role_id")
			delete(resource.InstanceState.Attributes, "role_id")
			resource.InstanceState.TypedAttributes = nil
		case "vault_okta_auth_backend":
			// Both are optional+computed. Leave membership out of configuration
			// so the parent cannot also manage standalone group mappings.
			delete(resource.Item, "group")
			delete(resource.Item, "user")
			if resource.Item["org_name"] != nil {
				delete(resource.Item, "organization")
			}
		case "vault_aws_secret_backend_role":
			if policyDocument, ok := resource.Item["policy_document"]; ok {
				// borrowed from providers/aws/aws_service.go
				sanitizedPolicy := regexp.MustCompile(`(\${[0-9A-Za-z:]+})`).
					ReplaceAllString(policyDocument.(string), "$$$1")
				resource.Item["policy_document"] = fmt.Sprintf(`<<POLICY
%s
POLICY`, sanitizedPolicy)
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
