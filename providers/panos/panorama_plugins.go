// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"log"
	"slices"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/plugin"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type PanoramaPluginsGenerator struct {
	PanosService
}

func (g *PanoramaPluginsGenerator) createGCPAccountResources() (resources []terraformutils.Resource) {
	l := g.list("panos_panorama_gcp_account", getGeneric{g.client.(*pango.Panorama).Panorama.GcpAccount, nil})

	for _, r := range l {
		resources = append(resources, terraformutils.NewSimpleResource(
			r,
			normalizeResourceName(r),
			"panos_panorama_gcp_account",
			"panos",
			[]string{},
		))
	}

	return resources
}

func (g *PanoramaPluginsGenerator) createGKEClusterResources(group string) (resources []terraformutils.Resource) {
	l := g.list("panos_panorama_gke_cluster", getGeneric{g.client.(*pango.Panorama).Panorama.GkeCluster, []string{group}})

	for _, r := range l {
		id := group + ":" + r
		resources = append(resources, terraformutils.NewSimpleResource(
			id,
			normalizeResourceName(id),
			"panos_panorama_gke_cluster",
			"panos",
			[]string{},
		))
	}

	return resources
}

func (g *PanoramaPluginsGenerator) createGKEClusterGroupResources() (resources []terraformutils.Resource) {
	l := g.list("panos_panorama_gke_cluster_group", getGeneric{g.client.(*pango.Panorama).Panorama.GkeClusterGroup, nil})

	for _, r := range l {
		resources = append(resources, terraformutils.NewSimpleResource(
			r,
			normalizeResourceName(r),
			"panos_panorama_gke_cluster_group",
			"panos",
			[]string{},
		))

		resources = append(resources, g.createGKEClusterResources(r)...)
	}

	return resources
}

func (g *PanoramaPluginsGenerator) InitResources() error {
	if err := g.Initialize(); err != nil {
		return err
	}

	// The SDK ignores a failed plugin query at login. Without the plugin, its
	// configuration does not exist and the SDK refuses to list it.
	var packages plugin.PackageListing
	if _, err := (checkedClient{g.client.(util.XapiClient)}).Op(plugin.GetPlugins{}, "", nil, &packages); err != nil {
		g.fail("installed plugins", err)
		return g.err
	}
	if !slices.ContainsFunc(packages.Answer, func(p plugin.PackageInfo) bool { return p.Name == "gcp" && p.Installed == "yes" }) {
		log.Printf("panos: skipping %s: the GCP plugin is not installed", g.Name)
		g.CountUnread(importreport.ReasonUnavailable, "")
		return nil
	}

	g.Resources = append(g.Resources, g.createGCPAccountResources()...)
	g.Resources = append(g.Resources, g.createGKEClusterGroupResources()...)

	return g.err
}

func (g *PanoramaPluginsGenerator) PostConvertHook() error {
	mapGKEClusterGroupNames := map[string]string{}

	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "panos_panorama_gke_cluster_group" {
			mapGKEClusterGroupNames[r.Item["name"].(string)] = "${" + r.InstanceInfo.Type + "." + r.ResourceName + ".name}"
		}
	}

	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "panos_panorama_gke_cluster" {
			if mapExists(mapGKEClusterGroupNames, r.Item, "gke_cluster_group") {
				r.Item["gke_cluster_group"] = mapGKEClusterGroupNames[r.Item["gke_cluster_group"].(string)]
			}
		}
	}

	return nil
}
