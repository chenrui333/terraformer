// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"github.com/PaloAltoNetworks/pango"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type FirewallDeviceConfigGenerator struct {
	PanosService
}

func (g *FirewallDeviceConfigGenerator) createResourcesFromList(o getGeneric, idPrefix, terraformResourceName string) (resources []terraformutils.Resource) {
	l := g.list(terraformResourceName, o)

	for _, r := range l {
		id := idPrefix + r
		resources = append(resources, terraformutils.NewSimpleResource(
			id,
			normalizeResourceName(r),
			terraformResourceName,
			"panos",
			[]string{},
		))
	}

	return resources
}

func (g *FirewallDeviceConfigGenerator) createGeneralSettingsResource(hostname string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		hostname,
		normalizeResourceName(hostname),
		"panos_general_settings",
		"panos",
		[]string{},
	)
}

func (g *FirewallDeviceConfigGenerator) createTelemetryResource(ipAddress, hostname string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		ipAddress,
		normalizeResourceName(hostname),
		"panos_telemetry",
		"panos",
		[]string{},
	)
}

func (g *FirewallDeviceConfigGenerator) createEmailServerProfileResources() []terraformutils.Resource {
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Firewall).Device.EmailServerProfile, []string{g.vsys}},
		g.vsys+":", "panos_email_server_profile",
	)
}

func (g *FirewallDeviceConfigGenerator) createHTTPServerProfileResources() []terraformutils.Resource {
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Firewall).Device.HttpServerProfile, []string{g.vsys}},
		g.vsys+":", "panos_http_server_profile",
	)
}

func (g *FirewallDeviceConfigGenerator) createSNMPTrapServerProfileResources() []terraformutils.Resource {
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Firewall).Device.SnmpServerProfile, []string{g.vsys}},
		g.vsys+":", "panos_snmptrap_server_profile",
	)
}

func (g *FirewallDeviceConfigGenerator) createSyslogServerProfileResources() []terraformutils.Resource {
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Firewall).Device.SyslogServerProfile, []string{g.vsys}},
		g.vsys+":", "panos_syslog_server_profile",
	)
}

func (g *FirewallDeviceConfigGenerator) InitResources() error {
	if err := g.Initialize(); err != nil {
		return err
	}

	if g.vsys == "vsys1" {
		g.vsys = "shared"
	}

	generalConfig, err := g.client.(*pango.Firewall).Device.GeneralSettings.Get()
	if err != nil {
		g.fail("panos_general_settings", err)
		return g.err
	}

	g.Resources = append(g.Resources, g.createGeneralSettingsResource(generalConfig.Hostname))
	g.Resources = append(g.Resources, g.createTelemetryResource(generalConfig.IpAddress, generalConfig.Hostname))
	g.Resources = append(g.Resources, g.createEmailServerProfileResources()...)
	g.Resources = append(g.Resources, g.createHTTPServerProfileResources()...)
	g.Resources = append(g.Resources, g.createSNMPTrapServerProfileResources()...)
	g.Resources = append(g.Resources, g.createSyslogServerProfileResources()...)

	return g.err
}

// PostConvertHook leaves out the NTP keys. PAN-OS returns them encrypted with
// its master key, which has a public default. They are optional and computed,
// and the provider merges its settings into those of the device, so an update
// without them keeps them.
//
// The proxy password cannot be left out in this way. The provider reads it as
// a placeholder, which any update would store as the password.
func (g *FirewallDeviceConfigGenerator) PostConvertHook() error {
	if err := g.SkipRefreshed(importreport.ReasonCredential, "panos_general_settings", "the provider replaces its proxy password with a placeholder, and an update would store that", terraformutils.HoldsAny("proxy_password")); err != nil {
		return err
	}
	for i := range g.Resources {
		r := &g.Resources[i]
		if r.InstanceInfo.Type != "panos_general_settings" {
			continue
		}
		for _, key := range []string{"ntp_primary_auth_key", "ntp_secondary_auth_key"} {
			if err := r.RemoveAttribute(key); err != nil {
				return err
			}
		}
	}
	return nil
}
