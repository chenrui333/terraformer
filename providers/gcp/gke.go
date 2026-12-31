// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"google.golang.org/api/compute/v1"
	container "google.golang.org/api/container/v1beta1"
)

const (
	gkeCluster  = "container_cluster"
	gkeNodePool = "container_node_pool"
)

var GkeAllowEmptyValues = []string{"labels."}

var GkeAdditionalFields = map[string]interface{}{}

type GkeGenerator struct {
	GCPService
}

func (g *GkeGenerator) initClusters(clusters *container.ListClustersResponse) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, cluster := range clusters.Clusters {
		resource := terraformutils.NewResource(
			cluster.Name,
			cluster.Name,
			"google_container_cluster",
			g.ProviderName,
			map[string]string{
				"name":     cluster.Name, // provider need cluster name as Required
				"project":  g.GetArgs()["project"].(string),
				"location": cluster.Location,
				"zone":     cluster.Zone,
				// Terraform-only protection is set by Google's importer, not cluster Read.
				"deletion_protection": "true",
			},
			GkeAllowEmptyValues,
			GkeAdditionalFields,
		)
		resource.IgnoreKeys = append(resource.IgnoreKeys,
			"^region$",
			"^additional_zones\\.(.*)",
			"^zone$",
			"^node_pool\\.(.*)",   // delete node_pool config from google_container_cluster
			"^node_config\\.(.*)", // delete node_config config from google_container_cluster
			"^ip_allocation_policy\\.[0-9]\\.cluster_secondary_range_name$",  // conflict with cluster_ipv4_cidr_block
			"^ip_allocation_policy\\.[0-9]\\.services_secondary_range_name$", // conflict with services_ipv4_cidr_block
			"^ip_allocation_policy\\.[0-9]\\.create_subnetwork")              // only for create new cluster conflict with others ip_allocation_policy fields
		resources = append(resources, resource)
		resources = append(resources, g.initNodePools(cluster.NodePools, cluster.Name, cluster.Location)...)
	}
	return resources
}

func (g *GkeGenerator) initNodePools(nodePools []*container.NodePool, clusterName, location string) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, nodePool := range nodePools {
		resources = append(resources, terraformutils.NewResource(
			nodePoolID(location, clusterName, nodePool.Name),
			clusterName+"_"+nodePool.Name,
			"google_container_node_pool",
			g.ProviderName,
			map[string]string{
				"location": location,
				"zone":     location,
				"project":  g.GetArgs()["project"].(string),
				"cluster":  clusterName, // provider need cluster name as Required
				"name":     nodePool.Name,
			},
			GkeAllowEmptyValues,
			GkeAdditionalFields,
		))
	}
	return resources
}

// Generate TerraformResources from GCP API,
func (g *GkeGenerator) InitResources() error {
	ctx := g.context()
	options, err := restRetries(ctx, containerAPI)
	if err != nil {
		return err
	}
	service, err := container.NewService(ctx, options...)
	if err != nil {
		return err
	}
	return g.listClusters(service)
}

func (g *GkeGenerator) listClusters(service *container.Service) error {
	// A cluster is in a region or in one of its zones. The list for a region
	// leaves out the zonal clusters, so list every location ("-") and select.
	location := fmt.Sprintf("projects/%s/locations/%s", g.GetArgs()["project"].(string), "-")
	clusters, err := service.Projects.Locations.Clusters.List(location).Context(g.context()).Do()
	if err != nil {
		// The import reporter classifies the error without logging the API body.
		return err
	}
	// A successful response can leave out the clusters of some zones.
	if slices.ContainsFunc(clusters.MissingZones, func(zone string) bool {
		return g.owns(zone) || locationRegion(zone) == ""
	}) {
		return importreport.Guidance("GKE did not return the clusters of every selected zone; retry the import later")
	}
	if clusters.Clusters, err = g.selectClusters(clusters.Clusters); err != nil {
		return err
	}
	g.Resources = g.initClusters(clusters)
	return nil
}

// owns reports whether this pass imports a location. A regional pass owns its
// region and the zones in it. GKE has no global clusters, so the global pass,
// the default of --regions, owns every location without a pass of its own.
func (g *GkeGenerator) owns(location string) bool {
	owner := locationRegion(location)
	if region := g.GetArgs()["region"].(compute.Region).Name; region != "" {
		return owner == region
	}
	regions, _ := g.GetArgs()["regions"].([]string)
	return !slices.Contains(regions, owner)
}

// selectClusters keeps the user's clusters that this pass owns.
func (g *GkeGenerator) selectClusters(clusters []*container.Cluster) ([]*container.Cluster, error) {
	project := g.GetArgs()["project"].(string)
	ids := g.values(gkeCluster, "id")
	fullID := func(c *container.Cluster) string {
		return scopedName(project, "location", c.Location, "clusters", c.Name)
	}
	clusterSelected := func(c *container.Cluster) bool {
		return (matchesValue(ids, c.Name) || matchesValue(ids, fullID(c))) && matchesValue(g.values(gkeCluster, "name"), c.Name) &&
			matchesValue(g.values(gkeCluster, "location"), c.Location)
	}
	poolSelected := func(c *container.Cluster) bool {
		return matchesValue(g.values(gkeNodePool, "location"), c.Location) && matchesValue(g.values(gkeNodePool, "cluster"), c.Name) &&
			slices.ContainsFunc(c.NodePools, func(p *container.NodePool) bool {
				return g.selected(gkeNodePool, nodePoolID(c.Location, c.Name, p.Name), "name", p.Name)
			})
	}
	var inside, outside, composer []*container.Cluster
	for _, c := range clusters {
		if _, ok := c.ResourceLabels["goog-composer-environment"]; ok {
			composer = append(composer, c)
			continue
		}
		switch {
		case g.owns(c.Location):
			inside = append(inside, c)
		case locationRegion(c.Location) == "":
			return nil, errors.New("gke: unexpected cluster location")
		default:
			outside = append(outside, c)
		}
	}
	// Another selected region can own the selection. If none does, the command
	// must not end as an empty import.
	regions, _ := g.GetArgs()["regions"].([]string)
	covered := func(c *container.Cluster) bool {
		return slices.Contains(regions, "global") || slices.Contains(regions, locationRegion(c.Location))
	}
	for _, kind := range []struct {
		name     string
		selected func(*container.Cluster) bool
	}{{gkeCluster, clusterSelected}, {gkeNodePool, poolSelected}} {
		if !g.typed(kind.name, "id", "name") || slices.ContainsFunc(inside, kind.selected) ||
			slices.ContainsFunc(outside, func(c *container.Cluster) bool { return covered(c) && kind.selected(c) }) {
			continue
		}
		if i := slices.IndexFunc(outside, kind.selected); i >= 0 {
			return nil, importreport.WithReason(importreport.ReasonOperatorInput, importreport.Guidance(fmt.Sprintf("the google_%s filter selects cluster %q outside the selected regions; use --regions=%s, or --regions=global for every location",
				kind.name, outside[i].Name, locationRegion(outside[i].Location))))
		}
	}
	users := slices.Clone(inside)
	for _, c := range outside {
		if covered(c) {
			users = append(users, c)
		} else if clusterSelected(c) {
			log.Printf("Skipping google_%s %q in %s: outside the selected regions", gkeCluster, c.Name, c.Location)
		}
	}
	if !g.typed(gkeCluster, "id", "name") {
		return inside, nil
	}
	// A name can also belong to a cluster of the user, and a Composer cluster
	// can be outside the selected regions. Refuse only a full ID, or a name that
	// selects nothing else.
	for _, c := range composer {
		if !clusterSelected(c) {
			continue
		}
		selectable := g.owns(c.Location) || covered(c)
		refused := (selectable && slices.Contains(ids, fullID(c))) || !slices.ContainsFunc(users, func(user *container.Cluster) bool {
			return clusterSelected(user) && (!selectable || user.Name == c.Name)
		})
		if err := g.ineligible(importreport.ReasonProviderManaged, gkeCluster, c.Name, "Cloud Composer manages it", refused); err != nil {
			return nil, err
		}
	}
	return inside, nil
}

// locationRegion returns the region of a region or zone, or "" for neither.
func locationRegion(location string) string {
	if computeRegion.MatchString(location) {
		return location
	}
	if region := location[:max(0, strings.LastIndexByte(location, '-'))]; computeRegion.MatchString(region) {
		return region
	}
	return ""
}

func nodePoolID(location, cluster, name string) string {
	return location + "/" + cluster + "/" + name
}

// InitialCleanup separates clusters that have one name in several locations.
// Node pool IDs already contain the location.
func (g *GkeGenerator) InitialCleanup() {
	g.separateScopes(gkeCluster, "location", "clusters")
	g.GCPService.InitialCleanup()
}

func (g *GkeGenerator) PostRefreshCleanup() {
	g.GCPService.PostRefreshCleanup()
	g.separateAddresses(func(attributes map[string]string) string {
		if cluster := attributes["cluster"]; cluster != "" {
			return attributes["location"] + "/" + cluster + "_" + attributes["name"]
		}
		return attributes["location"] + "/" + attributes["name"]
	})
}

func (g *GkeGenerator) PostConvertHook() error {
	for i, r := range g.Resources {
		if r.InstanceInfo.Type != "google_container_node_pool" {
			continue
		}
		if _, existNodeConfig := g.Resources[i].Item["node_config"]; existNodeConfig {
			if _, existMetadata := g.Resources[i].Item["node_config"].([]interface{})[0].(map[string]interface{})["metadata"]; existMetadata {
				for k, v := range g.Resources[i].Item["node_config"].([]interface{})[0].(map[string]interface{})["metadata"].(map[string]interface{}) {
					switch x := v.(type) {
					case bool:
						g.Resources[i].Item["node_config"].([]interface{})[0].(map[string]interface{})["metadata"].(map[string]interface{})[k] = strconv.FormatBool(x)
					default:
					}
				}
			}
		}
		for _, cluster := range g.Resources {
			if cluster.InstanceInfo.Type == "google_"+gkeCluster &&
				cluster.InstanceState.Attributes["name"] == r.InstanceState.Attributes["cluster"] &&
				cluster.InstanceState.Attributes["location"] == r.InstanceState.Attributes["location"] {
				g.Resources[i].Item["cluster"] = "${google_container_cluster." + cluster.ResourceName + ".name}"
			}
		}
	}

	// hacks for fix GCP API<=>provider<=>parser inconsistency
	for i, r := range g.Resources {
		if r.InstanceInfo.Type != "google_container_cluster" {
			continue
		}
		if r.Item["master_authorized_networks_config"] != nil {
			if len(r.Item["master_authorized_networks_config"].([]interface{})) == 0 {
				g.Resources[i].Item["master_authorized_networks_config"] = map[string]interface{}{}
			}
		}
		if r.Item["ip_allocation_policy"] != nil {
			if len(r.Item["ip_allocation_policy"].([]interface{})) == 0 {
				g.Resources[i].Item["ip_allocation_policy"] = map[string]interface{}{}
			}
		}
	}
	return nil
}
