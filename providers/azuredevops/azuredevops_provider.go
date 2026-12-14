// SPDX-License-Identifier: Apache-2.0

package azuredevops

import (
	"context"
	"errors"
	"os"

	"github.com/chenrui333/terraformer/terraformutils"
)

type AzureDevOpsProvider struct { //nolint
	terraformutils.Provider
	organizationURL     string
	personalAccessToken string
}

func (p *AzureDevOpsProvider) setEnvConfig() error {
	p.organizationURL = ""
	p.personalAccessToken = ""

	organizationURL := os.Getenv("AZDO_ORG_SERVICE_URL")
	if organizationURL == "" {
		return errors.New("environment variable AZDO_ORG_SERVICE_URL missing")
	}
	personalAccessToken := os.Getenv("AZDO_PERSONAL_ACCESS_TOKEN")
	if personalAccessToken == "" {
		return errors.New("environment variable AZDO_PERSONAL_ACCESS_TOKEN missing")
	}
	p.organizationURL = organizationURL
	p.personalAccessToken = personalAccessToken
	return nil
}

func (p *AzureDevOpsProvider) Init(_ []string) error {
	err := p.setEnvConfig()
	if err != nil {
		return err
	}
	return nil
}

func (p *AzureDevOpsProvider) VerifiedImportScope(ctx context.Context) (string, error) {
	return terraformutils.ImportScopeDigest(ctx, p.GetName(), p.organizationURL)
}

// InitPlan needs neither a new organization URL nor a personal access token.
func (p *AzureDevOpsProvider) InitPlan(args []string) error {
	*p = AzureDevOpsProvider{}
	if len(args) > 1 {
		return errors.New("azuredevops: unexpected plan arguments")
	}
	return nil
}

func (p *AzureDevOpsProvider) GetName() string {
	return "azuredevops"
}

func (p *AzureDevOpsProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{}
}

func (p AzureDevOpsProvider) GetResourceConnections() map[string]map[string][]string {
	supported := p.GetSupportedService()
	connections := make(map[string]map[string][]string)
	for serviceName, service := range supported {
		if service2, ok := service.(AzureDevOpsServiceGenerator); ok {
			if conn := service2.GetResourceConnections(); conn != nil {
				connections[serviceName] = conn
			}
		}
	}
	return connections
}

func (p *AzureDevOpsProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"project":        &ProjectGenerator{},
		"group":          &GroupGenerator{},
		"git_repository": &GitRepositoryGenerator{},
	}
}

func (p *AzureDevOpsProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New("azuredevops: " + serviceName + " not supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		"organizationURL":     p.organizationURL,
		"personalAccessToken": p.personalAccessToken,
	})
	return nil
}
