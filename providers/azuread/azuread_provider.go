// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"cmp"
	"context"
	"errors"
	"os"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/hashicorp/go-azure-sdk/sdk/environments"
)

type AzureADProvider struct { //nolint
	terraformutils.Provider
	tenantID     string
	clientID     string
	clientSecret string
	environment  *environments.Environment
}

func (p *AzureADProvider) setEnvConfig() error {
	p.tenantID = ""
	p.clientID = ""
	p.clientSecret = ""
	p.environment = nil

	if os.Getenv("ARM_METADATA_HOSTNAME") != "" {
		return errors.New("azuread: ARM_METADATA_HOSTNAME is not supported, because the provider plugin could then read another cloud than discovery; unset it and select the cloud with ARM_ENVIRONMENT")
	}
	// The provider plugin reads the same variable with the same names.
	environment, err := environments.FromName(cmp.Or(os.Getenv("ARM_ENVIRONMENT"), "global"))
	if err != nil {
		return errors.New("azuread: ARM_ENVIRONMENT must be global, usgovernmentl4, usgovernmentl5 or china")
	}
	tenantID := os.Getenv("ARM_TENANT_ID")
	if tenantID == "" {
		return errors.New("please set ARM_TENANT_ID in your environment")
	}
	clientID := os.Getenv("ARM_CLIENT_ID")
	if clientID == "" {
		return errors.New("please set ARM_CLIENT_ID in your environment")
	}
	clientSecret := os.Getenv("ARM_CLIENT_SECRET")
	if clientSecret == "" {
		return errors.New("please set ARM_CLIENT_SECRET in your environment")
	}
	p.tenantID = tenantID
	p.clientID = clientID
	p.clientSecret = clientSecret
	p.environment = environment
	return nil
}

func (p *AzureADProvider) Init(_ []string) error {
	err := p.setEnvConfig()
	if err != nil {
		return err
	}

	return nil
}

func (p *AzureADProvider) VerifiedImportScope(ctx context.Context) (string, error) {
	if p.environment == nil {
		return "", errors.New("azuread: provider is not initialized")
	}
	return terraformutils.ImportScopeDigest(ctx, p.GetName(), strings.ToLower(p.environment.Name), strings.ToLower(p.tenantID))
}

// InitPlan selects services without loading a Graph credential.
func (p *AzureADProvider) InitPlan(args []string) error {
	*p = AzureADProvider{}
	if len(args) > 1 { // The CLI passes only its resource group option.
		return errors.New("azuread: unexpected plan arguments")
	}
	return nil
}

func (p *AzureADProvider) GetName() string {
	return "azuread"
}

func (p *AzureADProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{}
}

func (AzureADProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p *AzureADProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"user":                &UserServiceGenerator{},
		"application":         &ApplicationServiceGenerator{},
		"group":               &GroupServiceGenerator{},
		"service_principal":   &ServicePrincipalServiceGenerator{},
		"app_role_assignment": &AppRoleAssignmentServiceGenerator{},
	}
}

func (p *AzureADProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New("azuread: " + serviceName + " not supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		"tenant_id":     p.tenantID,
		"client_id":     p.clientID,
		"client_secret": p.clientSecret,
		"environment":   p.environment,
	})
	return nil
}
