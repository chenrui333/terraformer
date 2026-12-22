// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
)

type PanoramaDeviceConfigGenerator struct {
	PanosService
}

func (g *PanoramaDeviceConfigGenerator) createResourcesFromList(o getGeneric, idPrefix string, useIDForResourceName bool, terraformResourceName string) (resources []terraformutils.Resource) {
	l := g.list(terraformResourceName, o)

	for _, r := range l {
		id := idPrefix + r
		resources = append(resources, terraformutils.NewSimpleResource(
			id,
			normalizeResourceName(func() string {
				if useIDForResourceName {
					return id
				}

				return r
			}()),
			terraformResourceName,
			"panos",
			[]string{},
		))
	}

	return resources
}

func (g *PanoramaDeviceConfigGenerator) createDeviceGroupResources() []terraformutils.Resource {
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Panorama).Panorama.DeviceGroup, []string{}},
		"", false, "panos_panorama_device_group",
	)
}

func (g *PanoramaDeviceConfigGenerator) createDeviceGroupParentResources() (resources []terraformutils.Resource) {
	if g.err != nil {
		return nil
	}
	p, err := g.client.(*pango.Panorama).Panorama.DeviceGroup.GetParents()
	if err != nil {
		g.fail("panos_device_group_parent", err)
		return nil
	}

	for dg, parent := range p {
		if parent != "" {
			resources = append(resources, terraformutils.NewResource(
				dg,
				normalizeResourceName(dg),
				"panos_device_group_parent",
				"panos",
				map[string]string{
					"device_group": dg,
					"parent":       parent,
				},
				[]string{},
				map[string]interface{}{},
			))
		}
	}

	return resources
}

func createAttributes(tmpl, ts, dg string) map[string]string {
	attributes := make(map[string]string)

	if tmpl != "" {
		attributes["template"] = tmpl
	}
	if ts != "" {
		attributes["template_stack"] = ts
	}
	if dg != "" {
		attributes["device_group"] = dg
	}

	return attributes
}

func createServerProfileResources(tmpl, ts, vsys, dg, terraformResourceName string, l []string) (resources []terraformutils.Resource) {
	attributes := createAttributes(tmpl, ts, dg)

	for _, r := range l {
		id := tmpl + ":" + ts + ":" + vsys + ":" + dg + ":" + r
		resources = append(resources, terraformutils.NewResource(
			id,
			normalizeResourceName(id),
			terraformResourceName,
			"panos",
			attributes,
			[]string{},
			map[string]interface{}{},
		))
	}

	return resources
}

// The SDK has no device-group location for these profiles.
func (g *PanoramaDeviceConfigGenerator) listServerProfiles(kind, node string, template getGeneric, dg string) []string {
	if dg == "" {
		return g.list(kind, template)
	}
	client := g.client.(util.XapiClient)
	path := append(util.DeviceGroupXpathPrefix(dg), "log-settings", node)
	return g.listNames(kind, func() ([]string, error) { return client.EntryListUsing(checkedClient{client}.Get, path) })
}

func (g *PanoramaDeviceConfigGenerator) createEmailServerProfileResources(tmpl, ts, vsys, dg string) (resources []terraformutils.Resource) {
	l := g.listServerProfiles("panos_panorama_email_server_profile", "email", getGeneric{g.client.(*pango.Panorama).Device.EmailServerProfile, []string{tmpl, ts, vsys}}, dg)

	return createServerProfileResources(tmpl, ts, vsys, dg, "panos_panorama_email_server_profile", l)
}

func (g *PanoramaDeviceConfigGenerator) createHTTPServerProfileResources(tmpl, ts, vsys, dg string) (resources []terraformutils.Resource) {
	l := g.listServerProfiles("panos_panorama_http_server_profile", "http", getGeneric{g.client.(*pango.Panorama).Device.HttpServerProfile, []string{tmpl, ts, vsys}}, dg)

	return createServerProfileResources(tmpl, ts, vsys, dg, "panos_panorama_http_server_profile", l)
}

func (g *PanoramaDeviceConfigGenerator) createSNMPTrapServerProfileResources(tmpl, ts, vsys, dg string) (resources []terraformutils.Resource) {
	l := g.listServerProfiles("panos_panorama_snmptrap_server_profile", "snmptrap", getGeneric{g.client.(*pango.Panorama).Device.SnmpServerProfile, []string{tmpl, ts, vsys}}, dg)

	return createServerProfileResources(tmpl, ts, vsys, dg, "panos_panorama_snmptrap_server_profile", l)
}

func (g *PanoramaDeviceConfigGenerator) createSyslogServerProfileResources(tmpl, ts, vsys, dg string) (resources []terraformutils.Resource) {
	l := g.listServerProfiles("panos_panorama_syslog_server_profile", "syslog", getGeneric{g.client.(*pango.Panorama).Device.SyslogServerProfile, []string{tmpl, ts, vsys}}, dg)

	return createServerProfileResources(tmpl, ts, vsys, dg, "panos_panorama_syslog_server_profile", l)
}

func (g *PanoramaDeviceConfigGenerator) createTemplateResources() []terraformutils.Resource {
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Panorama).Panorama.Template, []string{}},
		"", false, "panos_panorama_template",
	)
}

func (g *PanoramaDeviceConfigGenerator) createTemplateStackResources() []terraformutils.Resource {
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Panorama).Panorama.TemplateStack, []string{}},
		"", false, "panos_panorama_template_stack",
	)
}

func (g *PanoramaDeviceConfigGenerator) createTemplateVariableResources(tmpl, ts string) []terraformutils.Resource {
	return g.createResourcesFromList(getGeneric{g.client.(*pango.Panorama).Panorama.TemplateVariable, []string{tmpl, ts}},
		tmpl+":"+ts+":", true, "panos_panorama_template_variable",
	)
}

func (g *PanoramaDeviceConfigGenerator) InitResources() error {
	if err := g.Initialize(); err != nil {
		return err
	}

	g.Resources = append(g.Resources, g.createTemplateStackResources()...)
	g.Resources = append(g.Resources, g.createTemplateResources()...)
	g.Resources = append(g.Resources, g.createDeviceGroupResources()...)
	g.Resources = append(g.Resources, g.createDeviceGroupParentResources()...)

	ts := g.list("template stack", getGeneric{g.client.(*pango.Panorama).Panorama.TemplateStack, nil})
	for _, v := range ts {
		g.Resources = append(g.Resources, g.createTemplateVariableResources("", v)...)

		vsysList := g.list("vsys", getGeneric{g.client.(*pango.Panorama).Vsys, []string{"", v}})
		vsysList = append(vsysList, "shared")

		for _, vsys := range vsysList {
			g.Resources = append(g.Resources, g.createEmailServerProfileResources("", v, vsys, "")...)
			g.Resources = append(g.Resources, g.createHTTPServerProfileResources("", v, vsys, "")...)
			g.Resources = append(g.Resources, g.createSNMPTrapServerProfileResources("", v, vsys, "")...)
			g.Resources = append(g.Resources, g.createSyslogServerProfileResources("", v, vsys, "")...)
		}
	}

	tmpl := g.list("template", getGeneric{g.client.(*pango.Panorama).Panorama.Template, nil})
	for _, v := range tmpl {
		g.Resources = append(g.Resources, g.createTemplateVariableResources(v, "")...)

		vsysList := g.list("vsys", getGeneric{g.client.(*pango.Panorama).Vsys, []string{v, ""}})
		vsysList = append(vsysList, "shared")

		for _, vsys := range vsysList {
			g.Resources = append(g.Resources, g.createEmailServerProfileResources(v, "", vsys, "")...)
			g.Resources = append(g.Resources, g.createHTTPServerProfileResources(v, "", vsys, "")...)
			g.Resources = append(g.Resources, g.createSNMPTrapServerProfileResources(v, "", vsys, "")...)
			g.Resources = append(g.Resources, g.createSyslogServerProfileResources(v, "", vsys, "")...)
		}
	}

	dg := g.list("device group", getGeneric{g.client.(*pango.Panorama).Panorama.DeviceGroup, nil})
	for _, v := range dg {
		g.Resources = append(g.Resources, g.createEmailServerProfileResources("", "", "", v)...)
		g.Resources = append(g.Resources, g.createHTTPServerProfileResources("", "", "", v)...)
		g.Resources = append(g.Resources, g.createSNMPTrapServerProfileResources("", "", "", v)...)
		g.Resources = append(g.Resources, g.createSyslogServerProfileResources("", "", "", v)...)
	}

	// TODO: Panorama's own profiles are not yet supported by the Terraform provider

	return g.err
}
