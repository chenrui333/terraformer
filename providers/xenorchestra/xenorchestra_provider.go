// SPDX-License-Identifier: Apache-2.0

package xenorchestra

import (
	"errors"
	"os"

	"github.com/chenrui333/terraformer/terraformutils"
)

type XenorchestraProvider struct { //nolint
	terraformutils.Provider
	url      string
	user     string
	password string
}

func (p *XenorchestraProvider) Init(_ []string) error {
	p.url = ""
	p.user = ""
	p.password = ""

	url := os.Getenv("XOA_URL")
	if url == "" {
		return errors.New("set XOA_URL env var")
	}

	// Discovery uses password authentication. The Vates plugin can otherwise
	// refresh under a different identity from the environment.
	if os.Getenv("XOA_TOKEN") != "" {
		return errors.New("unset XOA_TOKEN: Xen Orchestra discovery and refresh require XOA_USER and XOA_PASSWORD")
	}

	user := os.Getenv("XOA_USER")
	if user == "" {
		return errors.New("set XOA_USER env var")
	}

	password := os.Getenv("XOA_PASSWORD")
	if password == "" {
		return errors.New("set XOA_PASSWORD env var")
	}
	p.url = url
	p.user = user
	p.password = password

	return nil
}

func (p *XenorchestraProvider) GetName() string {
	return "xenorchestra"
}

func (p *XenorchestraProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"xenorchestra": map[string]interface{}{
				// username and password are read from XOA_USER and XOA_PASSWORD;
				// never write credentials to provider.tf.
				"url": p.url,
			},
		},
	}
}

func (XenorchestraProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}

func (p *XenorchestraProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"acl":          &AclGenerator{},
		"resource_set": &ResourceSetGenerator{},
	}
}

func (p *XenorchestraProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New("xenorchestra: " + serviceName + " not supported service")
	}
	p.Service.SetArgs(map[string]interface{}{
		"url":      p.url,
		"username": p.user,
		"password": p.password,
	})
	return nil
}
