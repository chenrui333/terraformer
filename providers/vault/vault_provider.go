package vault

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/zclconf/go-cty/cty"
)

type Provider struct {
	terraformutils.Provider
	token        string
	address      string
	namespace    string
	renderOnly   bool
	ownedEngines map[string]bool
}

func (p *Provider) Init(args []string) error {
	*p = Provider{
		address:   os.Getenv("VAULT_ADDR"),
		namespace: os.Getenv("VAULT_NAMESPACE"),
		token:     os.Getenv("VAULT_TOKEN"),
	}

	if len(args) > 0 && args[0] != "" {
		p.address = args[0]
	}

	if len(args) > 1 && args[1] != "" {
		p.token = args[1]
	}

	if p.address != "" {
		u, err := url.Parse(p.address)
		if err != nil || u.User != nil || strings.ContainsAny(p.address, "?#") {
			return errors.New("vault: use an address without credentials, query or fragment")
		}
	}
	return nil
}

func (p *Provider) VerifiedImportScope(ctx context.Context) (string, error) {
	return terraformutils.ImportScopeDigest(ctx, p.GetName(), p.address, "namespace="+p.namespace)
}

// Neither a saved address nor ambient credentials are needed to render.
func (p *Provider) InitPlan(_ []string) error {
	*p = Provider{renderOnly: true}
	return nil
}

func (p *Provider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"token":                    cty.StringVal(p.token),
		"address":                  cty.StringVal(p.address),
		"namespace":                cty.StringVal(p.namespace),
		"skip_child_token":         cty.True,
		"set_namespace_from_token": cty.False,
	})
}

func (p *Provider) GetName() string {
	return "vault"
}

// ValidateImport runs after wildcard expansion and exclusions. Reserve selected
// engines before filtering so a filtered-out backend cannot reappear via mount.
func (p *Provider) ValidateImport(resources []string) error {
	// The provider appends this override to the configured namespace even
	// during ordinary reads. Discovery uses VAULT_NAMESPACE alone.
	if os.Getenv("TERRAFORM_VAULT_NAMESPACE_IMPORT") != "" {
		return errors.New("vault: unset TERRAFORM_VAULT_NAMESPACE_IMPORT; use VAULT_NAMESPACE for both discovery and refresh")
	}
	// Refuse ambient endpoint substitution before the Terraform provider
	// starts and sends the supplied token to lookup-self.
	if os.Getenv("VAULT_AGENT_ADDR") != "" {
		return errors.New("vault: unset VAULT_AGENT_ADDR; specify the endpoint with VAULT_ADDR")
	}
	if raw := os.Getenv("VAULT_SRV_LOOKUP"); raw != "" {
		if enabled, err := strconv.ParseBool(raw); err != nil || enabled {
			return errors.New("vault: disable VAULT_SRV_LOOKUP; specify the endpoint with VAULT_ADDR")
		}
	}
	services := p.GetSupportedService()
	p.ownedEngines = make(map[string]bool)
	for _, name := range resources {
		g, ok := services[name].(*ServiceGenerator)
		if !ok {
			return fmt.Errorf("vault: unsupported service %q; see docs/vault.md for migration guidance", name)
		}
		if strings.HasSuffix(name, "_secret_backend") {
			p.ownedEngines[g.mountType] = true
		}
	}
	if p.address == "" || p.token == "" {
		return errors.New("vault: set VAULT_ADDR and VAULT_TOKEN for discovery and refresh")
	}
	return nil
}

func (p *Provider) InitService(serviceName string, verbose bool) error {
	if terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		if p.renderOnly {
			return nil
		}
		g := p.Service.(*ServiceGenerator)
		if serviceName == "mount" {
			g.ownedEngines = p.ownedEngines
		}
		return g.setVaultClient(p.address, p.token, p.namespace)
	}
	return errors.New(p.GetName() + ": " + serviceName + " not supported service")
}

func getSupportedMountServices() map[string]terraformutils.ServiceGenerator {
	services := make(map[string]terraformutils.ServiceGenerator)
	mapping := map[string][]string{
		"secret_backend":      {"ad", "aws", "azure", "consul", "gcp", "nomad", "pki", "rabbitmq", "terraform_cloud"},
		"secret_backend_role": {"ad", "aws", "azure", "consul", "database", "pki", "rabbitmq", "ssh"},
		"auth_backend":        {"gcp", "github", "jwt", "ldap", "okta"},
		"auth_backend_role":   {"alicloud", "approle", "aws", "azure", "gcp", "jwt", "kubernetes", "token"},
		"auth_backend_user":   {"ldap"},
		"auth_backend_group":  {"ldap", "okta"},
	}
	for resource, mountTypes := range mapping {
		for _, mountType := range mountTypes {
			name := mountType + "_" + resource
			if mountType == "terraform_cloud" {
				mountType = "terraform"
			}
			services[name] = &ServiceGenerator{mountType: mountType, resource: resource}
		}
	}
	return services
}

func (p *Provider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	generators := getSupportedMountServices()
	generators["policy"] = &ServiceGenerator{resource: "policy"}
	generators["identity_entity"] = &ServiceGenerator{resource: "identity_entity"}
	generators["identity_group"] = &ServiceGenerator{resource: "identity_group"}
	generators["mount"] = &ServiceGenerator{resource: "mount"}
	return generators
}

func (Provider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (Provider) GetProviderData(_ ...string) map[string]interface{} {
	// Keep plan-time authentication read-only too. The endpoint and token
	// still come from the operator's trusted environment.
	return map[string]any{
		"provider": map[string]any{
			"vault": map[string]any{
				"skip_child_token":         true,
				"set_namespace_from_token": false,
			},
		},
	}
}
