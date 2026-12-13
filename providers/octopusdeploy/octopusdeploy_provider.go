package octopusdeploy

import (
	"errors"
	"os"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/zclconf/go-cty/cty"
)

type OctopusDeployProvider struct { //nolint
	terraformutils.Provider
	address string
	apiKey  string
}

func (p *OctopusDeployProvider) Init(args []string) error {
	p.address = ""
	p.apiKey = ""

	address := os.Getenv("OCTOPUS_CLI_SERVER")
	if len(args) > 0 && args[0] != "" {
		address = args[0]
	}
	if address == "" {
		return errors.New("server requirement")
	}

	apiKey := os.Getenv("OCTOPUS_CLI_API_KEY")
	if len(args) > 1 && args[1] != "" {
		apiKey = args[1]
	}
	if apiKey == "" {
		return errors.New("api-key requirement")
	}

	p.address = address
	p.apiKey = apiKey
	return nil
}

func (p *OctopusDeployProvider) GetName() string {
	return "octopusdeploy"
}

func (p *OctopusDeployProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"octopusdeploy": map[string]interface{}{
				"address": p.address,
			},
		},
	}
}

func (OctopusDeployProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p *OctopusDeployProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"environments":        &GenericGenerator{APIService: "environments"},
		"libraryvariablesets": &GenericGenerator{APIService: "libraryvariablesets"},
		"lifecycles":          &GenericGenerator{APIService: "lifecycles"},
		"projects":            &GenericGenerator{APIService: "projects"},
		"projectgroups":       &GenericGenerator{APIService: "projectgroups"},
		"projecttriggers":     &GenericGenerator{APIService: "projecttriggers"},
		"tagsets":             &GenericGenerator{APIService: "tagsets"},
	}
}

func (p *OctopusDeployProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		switch serviceName {
		case "accounts", "feeds":
			return errors.New("octopusdeploy: " + serviceName + " has no generic Terraform resource; choose a type-specific resource manually (see docs/octopus.md)")
		case "certificates":
			return errors.New("octopusdeploy: certificates cannot recover required certificate_data from the API (see docs/octopus.md)")
		}
		return errors.New("octopusdeploy: " + serviceName + " not supported service, see list sub-command")
	}
	p.Service.SetArgs(map[string]interface{}{
		"api_key": p.apiKey,
		"address": p.address,
	})

	return nil
}

// GetConfig return map of provider config for OctopusDeployProvider
func (p *OctopusDeployProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"api_key": cty.StringVal(p.apiKey),
		"address": cty.StringVal(p.address),
	})
}

func (p *OctopusDeployProvider) GetBasicConfig() cty.Value {
	return p.GetConfig()
}
