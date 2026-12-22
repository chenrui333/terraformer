// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/zclconf/go-cty/cty"
)

type PanosProvider struct { //nolint
	terraformutils.Provider
	V2 bool
	// RuleGroups lists the rule services selected by name, never by wildcard.
	RuleGroups []string
	vsys       string
	endpoint   string
	location   objectLocation
}

// The v1 resource types and scoped IDs cannot be refreshed by the v2 plugin.
func checkProviderVersion() error {
	const guidance = `set PaloAltoNetworks/panos to ">= 1.8.3, < 2.0.0" in required_providers and run terraform init in a clean directory`
	version := strings.TrimPrefix(providerwrapper.GetProviderVersion("panos"), "~> ")
	if version == "" {
		return errors.New("panos: cannot determine installed provider version; " + guidance)
	}

	// Require the full stable release number, not a partial match or prerelease.
	var minor, patch uint
	if _, err := fmt.Sscanf(version, "1.%d.%d", &minor, &patch); err != nil ||
		version != fmt.Sprintf("1.%d.%d", minor, patch) || minor < 8 || (minor == 8 && patch < 3) {
		return fmt.Errorf("panos: unsupported provider version %q; %s", version, guidance)
	}
	return nil
}

func (p *PanosProvider) Init(args []string) error {
	p.vsys, p.endpoint = "", ""
	p.location = objectLocation{}
	if p.V2 {
		return p.initV2(args)
	}

	// Saved plans also carry the hashed device endpoint for output ownership.
	var vsys, endpoint string
	switch len(args) {
	case 1:
		vsys = args[0]
	case 2:
		vsys, endpoint = args[0], args[1]
	}
	if vsys == "" {
		return errors.New("panos: vsys is required")
	}

	// Saved plans bypass device discovery but still emit a provider constraint.
	if err := checkProviderVersion(); err != nil {
		return err
	}

	p.vsys, p.endpoint = vsys, endpoint

	return nil
}

func (p *PanosProvider) GetName() string {
	return "panos"
}

func (p *PanosProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{}
}

func (p *PanosProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{})
}

func (p *PanosProvider) GetBasicConfig() cty.Value {
	return p.GetConfig()
}

func (p *PanosProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New(p.GetName() + ": " + serviceName + " not supported service")
	}

	p.Service.SetArgs(map[string]interface{}{
		"vsys": p.vsys,
	})

	return nil
}

func (p *PanosProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	if p.V2 {
		services := make(map[string]terraformutils.ServiceGenerator, len(v2Objects))
		for name, object := range v2Objects {
			if p.location.kind == "" || object.scope&p.location.scope() != 0 {
				services[name] = &objectGenerator{location: p.location, ruleGroups: p.RuleGroups}
			}
		}
		// List the services in the CLI catalog but never expand a wildcard to them.
		for name := range ruleFamilies {
			if p.location.kind == "" || (p.location.kind == "vsys" && slices.Contains(p.RuleGroups, name)) {
				services[name] = &ruleGenerator{location: p.location, ruleGroups: p.RuleGroups}
			}
		}
		return services
	}
	return map[string]terraformutils.ServiceGenerator{
		"firewall_device_config": &FirewallDeviceConfigGenerator{},
		"firewall_networking":    &FirewallNetworkingGenerator{},
		"firewall_objects":       &FirewallObjectsGenerator{},
		"firewall_policy":        &FirewallPolicyGenerator{},
		"panorama_device_config": &PanoramaDeviceConfigGenerator{},
		"panorama_networking":    &PanoramaNetworkingGenerator{},
		"panorama_objects":       &PanoramaObjectsGenerator{},
		"panorama_plugins":       &PanoramaPluginsGenerator{},
		"panorama_policy":        &PanoramaPolicyGenerator{},
	}
}

func (PanosProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{}
}
