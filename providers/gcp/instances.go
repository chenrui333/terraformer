// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"google.golang.org/api/compute/v1"
)

var instancesAllowEmptyValues = []string{"labels."}

var instancesAdditionalFields = map[string]interface{}{}

const computeInstance = "compute_instance"

type InstancesGenerator struct {
	GCPService
}

// InitialCleanup separates instances that have one name in several zones.
func (g *InstancesGenerator) InitialCleanup() {
	g.separateScopes(computeInstance, "zone", "instances")
	g.GCPService.InitialCleanup()
}

func (g *InstancesGenerator) PostRefreshCleanup() {
	g.GCPService.PostRefreshCleanup()
	g.separateAddresses(zonalLabel)
}

// Run on instancesList and create for each TerraformResource
func (g InstancesGenerator) createResources(ctx context.Context, instancesList *compute.InstancesListCall, zone string) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	seen := pageTokens{}
	if err := instancesList.Pages(ctx, func(page *compute.InstanceList) error {
		for _, obj := range page.Items {
			// Skip GKE nodes without a log line for each. Only a selected one fails.
			if strings.HasPrefix(obj.Name, "gke-") {
				full := scopedName(g.GetArgs()["project"].(string), "zone", zone, "instances", obj.Name)
				if g.typed(computeInstance, "id", "name") && matchesValue(g.values(computeInstance, "zone"), zone) &&
					(g.selected(computeInstance, obj.Name, "name", obj.Name) || g.selected(computeInstance, full, "name", obj.Name)) {
					return g.ineligible(importreport.ReasonProviderManaged, computeInstance, obj.Name, "the gke- prefix marks a node that GKE manages", true)
				}
				reason := importreport.ReasonUnsupported
				// GKE puts this label on its nodes. A name alone proves nothing.
				if _, node := obj.Labels["goog-gke-node"]; node {
					reason = importreport.ReasonProviderManaged
				}
				g.CountSkipped(reason, "google_"+computeInstance, obj.Name)
				continue
			}
			resource := terraformutils.NewResource(
				obj.Name,
				obj.Name,
				"google_compute_instance",
				g.ProviderName,
				map[string]string{
					"name":    obj.Name,
					"project": g.GetArgs()["project"].(string),
					"zone":    zone,
					"disk.#":  "0",
				},
				instancesAllowEmptyValues,
				instancesAdditionalFields,
			)
			resource.IgnoreKeys = append(resource.IgnoreKeys, "^boot_disk.[0-9].initialize_params\\.(.*)")
			resources = append(resources, resource)
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return nil, fmt.Errorf("list instances: %w", err)
	}
	return resources, nil
}

// Google reads an untagged NIC as VLAN 0, but only accepts explicit tags
// from 2 to 255. Omit the sentinel from configuration, not refreshed state.
func (g *InstancesGenerator) PostConvertHook() error {
	g.OmitZero("google_compute_instance", "network_interface.vlan")
	return nil
}

// Generate TerraformResources from GCP API,
// from each instances create 1 TerraformResource
// Need instances name as ID for terraform resource
func (g *InstancesGenerator) InitResources() error {
	ctx := context.Background()
	computeService, err := newComputeService(ctx)
	if err != nil {
		return err
	}

	for _, zoneLink := range g.GetArgs()["region"].(compute.Region).Zones {
		t := strings.Split(zoneLink, "/")
		zone := t[len(t)-1]
		instancesList := computeService.Instances.List(g.GetArgs()["project"].(string), zone)
		resources, err := g.createResources(ctx, instancesList, zone)
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)
	}
	return nil
}
