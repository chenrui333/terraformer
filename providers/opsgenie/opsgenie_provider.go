package opsgenie

import (
	"errors"
	"os"

	"github.com/opsgenie/opsgenie-go-sdk-v2/client"
	"github.com/sirupsen/logrus"
	"github.com/zclconf/go-cty/cty"

	"github.com/chenrui333/terraformer/terraformutils"
)

type OpsgenieProvider struct { //nolint
	terraformutils.Provider

	APIKey string
	apiURL client.ApiUrl
}

func (p *OpsgenieProvider) Init(args []string) error {
	p.Service = nil
	p.APIKey = ""
	p.apiURL = ""

	apiKey := os.Getenv("OPSGENIE_API_KEY")
	if len(args) > 0 && args[0] != "" {
		apiKey = args[0]
	}
	if apiKey == "" {
		return errors.New("required API Key missing")
	}

	// New plans record the discovery host, including an empty value for the
	// default region. Older plans have only the credential argument.
	host := os.Getenv("OPSGENIE_API_URL")
	if len(args) > 1 {
		host = args[1]
	}
	// The SDK expects a bare host and can fall back to HTTP for other names.
	switch endpoint := client.ApiUrl(host); endpoint {
	case "":
		p.apiURL = client.API_URL
	case client.API_URL, client.API_URL_EU, client.API_URL_SANDBOX:
		p.apiURL = endpoint
	default:
		return errors.New("OPSGENIE_API_URL must be api.opsgenie.com, api.eu.opsgenie.com or api.sandbox.opsgenie.com")
	}
	p.APIKey = apiKey
	return nil
}

func (p *OpsgenieProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New(p.GetName() + ": " + serviceName + " not supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		"config": &client.Config{
			ApiKey:         p.APIKey,
			OpsGenieAPIURL: p.apiURL,
			// The SDK logs the raw API response before returning the error.
			// Let the importer classify and report it without exposing the body.
			LogLevel: logrus.FatalLevel,
		},
	})
	return nil
}

func (p *OpsgenieProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"api_key": cty.StringVal(p.APIKey),
		"api_url": cty.StringVal(string(p.apiURL)),
	})
}

func (p *OpsgenieProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			p.GetName(): map[string]interface{}{"api_url": string(p.apiURL)},
		},
	}
}

func (p *OpsgenieProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p *OpsgenieProvider) GetName() string {
	return "opsgenie"
}

func (p *OpsgenieProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"user":    &UserGenerator{},
		"team":    &TeamGenerator{},
		"service": &ServiceGenerator{},
	}
}
