// SPDX-License-Identifier: Apache-2.0
package xenorchestra

import (
	"log"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/ddelnano/terraform-provider-xenorchestra/client"
)

type ResourceSetGenerator struct {
	XenorchestraService
}

func (g ResourceSetGenerator) createResources(sets []client.ResourceSet) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, set := range sets {
		if set.Id == "" || set.Name == "" {
			log.Printf("Skipping Xen Orchestra resource set (ID %q, name %q): missing ID or name", set.Id, set.Name)
			g.CountObjects(importreport.ReasonIncompleteDiscovery, "xenorchestra_resource_set", 1)
			continue
		}
		// The provider requires a limit block but drops zero totals on read.
		limits := set.Limits
		if limits.Cpus.Total == 0 && limits.Memory.Total == 0 && limits.Disk.Total == 0 {
			log.Printf("Skipping Xen Orchestra resource set %q: no nonzero CPU, memory or disk limit", set.Id)
			g.CountSkipped(importreport.ReasonUnsupported, "xenorchestra_resource_set", set.Id)
			continue
		}
		resources = append(resources, terraformutils.NewSimpleResource(
			set.Id,
			set.Id,
			"xenorchestra_resource_set",
			"xenorchestra",
			[]string{}))
	}
	return resources
}

func (g *ResourceSetGenerator) InitResources() error {
	client, err := g.generateClient()
	if err != nil {
		return err
	}
	sets, err := client.GetResourceSets()
	if err != nil {
		return err
	}
	g.Resources = g.createResources(sets)
	return nil
}
