package ionoscloud

import (
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type ContainerRegistryGenerator struct {
	Service
}

func (g *ContainerRegistryGenerator) InitResources() error {
	client := g.generateClient()
	containerRegistryAPIClient := client.ContainerRegistryAPIClient
	resourceType := "ionoscloud_container_registry"

	registries, err := helpers.GetAllRegistries(g.unreadList, containerRegistryAPIClient)
	if err != nil {
		return err
	}
	for _, registry := range registries {
		if registry.Properties == nil || registry.Properties.Name == nil {
			log.Printf("[WARNING] 'nil' values in the response for the registry with ID %v, skipping this resource.", *registry.Id)
			g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*registry.Id,
			*registry.Properties.Name+"-"+*registry.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}
