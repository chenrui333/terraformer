// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"

	"google.golang.org/api/compute/v1"
)

var instancesAllowEmptyValues = []string{"labels."}

var instancesAdditionalFields = map[string]interface{}{}

type InstancesGenerator struct {
	GCPService
}

// Run on instancesList and create for each TerraformResource
func (g InstancesGenerator) createResources(ctx context.Context, instancesList *compute.InstancesListCall, zone string) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	if err := instancesList.Pages(ctx, func(page *compute.InstanceList) error {
		for _, obj := range page.Items {
			if strings.HasPrefix(obj.Name, "gke-") {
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
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list instances: %w", err)
	}
	return resources, nil
}

// Google reads an untagged NIC as VLAN 0, but only accepts explicit tags
// from 2 to 255. Omit the sentinel from configuration, not refreshed state.
func (g *InstancesGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		interfaces, _ := resource.Item["network_interface"].([]interface{})
		for _, raw := range interfaces {
			nic, _ := raw.(map[string]interface{})
			if nic["vlan"] == "0" {
				delete(nic, "vlan")
			}
		}
	}
	return nil
}

// Generate TerraformResources from GCP API,
// from each instances create 1 TerraformResource
// Need instances name as ID for terraform resource
func (g *InstancesGenerator) InitResources() error {
	ctx := context.Background()
	computeService, err := compute.NewService(ctx)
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
