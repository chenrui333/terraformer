// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"github.com/zclconf/go-cty/cty"
)

type ProviderGenerator interface {
	Init(args []string) error
	InitService(serviceName string, verbose bool) error
	GetName() string
	GetService() ServiceGenerator
	GetConfig() cty.Value
	GetSupportedService() map[string]ServiceGenerator
	// GetProviderData renders the provider block. The argument is the version
	// constraint of the output. Without it, the installed plugin decides.
	GetProviderData(arg ...string) map[string]interface{}
	GetResourceConnections() map[string]map[string][]string
}

type ProviderWithSource interface {
	GetSource() string
}

type Provider struct {
	Service ServiceGenerator
	Config  cty.Value
}

func SelectProviderService(provider *Provider, services map[string]ServiceGenerator, name string, verbose bool, providerName string) bool {
	provider.Service = nil
	service, ok := services[name]
	if !ok {
		return false
	}
	provider.Service = service
	ConfigureService(service, name, verbose, providerName)
	return true
}

func (p *Provider) Init(_ []string) error {
	panic("implement me")
}

func (p *Provider) GetConfig() cty.Value {
	// An environment-configured provider still expects a configuration
	// object. A top-level null cannot be decoded into a framework model.
	if p.Config == cty.NilVal {
		return cty.EmptyObjectVal
	}
	return p.Config
}

func (p *Provider) GetName() string {
	panic("implement me")
}

func (p *Provider) GetService() ServiceGenerator {
	return p.Service
}

func (p *Provider) GetSupportedService() map[string]ServiceGenerator {
	panic("implement me")
}

func (p *Provider) GetBasicConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{})
}
