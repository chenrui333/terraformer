package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	containerRegistry "github.com/ionos-cloud/sdk-go-container-registry"
)

type ContainerRegistryTokenGenerator struct {
	Service
}

func (g *ContainerRegistryTokenGenerator) InitResources() error {
	client := g.generateClient()
	crClient := client.ContainerRegistryAPIClient
	resourceType := "ionoscloud_container_registry_token"

	registries, err := helpers.GetAllRegistries(g.unreadList, crClient)
	if err != nil {
		return err
	}
	for _, registry := range registries {
		crTokens, err := helpers.AllItems(g.unreadList, helpers.RegistryTokens{ApiRegistriesTokensGetRequest: crClient.TokensApi.RegistriesTokensGet(context.TODO(), *registry.Id)}, (*containerRegistry.TokensResponse).GetItems, (*containerRegistry.TokensResponse).GetLinks)
		if err != nil {
			return err
		}
		for _, crToken := range crTokens {
			if crToken.Properties == nil || crToken.Properties.Name == nil {
				log.Printf("[WARNING] 'nil' values in the response for the container registry token with ID: %v, skipping this resource", *crToken.Id)
				g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*crToken.Id,
				*crToken.Properties.Name+"-"+*crToken.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{"registry_id": *registry.Id},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
