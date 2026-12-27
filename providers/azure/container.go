// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerinstance/armcontainerinstance/v3"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerregistry/armcontainerregistry/v3"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type ContainerGenerator struct {
	AzureService
}

func (g *ContainerGenerator) listAndAddForContainerGroup() ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, resourceGroup, credential, clientOptions := g.getClientArgs()

	client, err := armcontainerinstance.NewContainerGroupsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	var groups []*armcontainerinstance.ContainerGroup
	if resourceGroup != "" {
		pager := client.NewListByResourceGroupPager(resourceGroup, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			groups = append(groups, page.Value...)
		}
	} else {
		pager := client.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			groups = append(groups, page.Value...)
		}
	}

	groups, err = unmanaged(&g.AzureService, groups, func(r *armcontainerinstance.ContainerGroup) *string { return r.ID }, "container_group")
	if err != nil {
		return nil, err
	}
	for _, containerGroup := range groups {
		resources = append(resources, terraformutils.NewSimpleResource(
			*containerGroup.ID,
			*containerGroup.Name,
			"azurerm_container_group",
			g.ProviderName,
			[]string{}))
	}

	return resources, nil
}

// The registry service returns "webhooks" here, which AzureRM cannot parse.
const registryWebhookShape = "Microsoft.ContainerRegistry/registries/*/webHooks/*"

func (g *ContainerGenerator) listRegistryWebhooks(resourceGroupName string, registryName string) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, _, credential, clientOptions := g.getClientArgs()

	client, err := armcontainerregistry.NewWebhooksClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	pager := client.NewListPager(resourceGroupName, registryName, nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, webhook := range page.Value {
			id, err := armShape(*webhook.ID, registryWebhookShape)
			if err != nil {
				return nil, err
			}
			resources = append(resources, terraformutils.NewSimpleResource(
				id,
				*webhook.Name,
				"azurerm_container_registry_webhook",
				g.ProviderName,
				[]string{}))
		}
	}
	return resources, nil
}

func (g *ContainerGenerator) listAndAddForContainerRegistry() ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID, resourceGroup, credential, clientOptions := g.getClientArgs()

	client, err := armcontainerregistry.NewRegistriesClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	var registries []*armcontainerregistry.Registry
	if resourceGroup != "" {
		pager := client.NewListByResourceGroupPager(resourceGroup, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			registries = append(registries, page.Value...)
		}
	} else {
		pager := client.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			registries = append(registries, page.Value...)
		}
	}

	registries, err = unmanaged(&g.AzureService, registries, func(r *armcontainerregistry.Registry) *string { return r.ID }, "container_registry", "container_registry_webhook")
	if err != nil {
		return nil, err
	}
	for _, containerRegistry := range registries {
		resources = append(resources, terraformutils.NewSimpleResource(
			*containerRegistry.ID,
			*containerRegistry.Name,
			"azurerm_container_registry",
			g.ProviderName,
			[]string{}))

		id, err := ParseAzureResourceID(*containerRegistry.ID)
		if err != nil {
			return nil, err
		}

		webhooks, err := g.listRegistryWebhooks(id.ResourceGroup, *containerRegistry.Name)
		if err != nil {
			return resources, err
		}
		resources = append(resources, webhooks...)
	}

	return resources, nil
}

// Webhook headers and callback URLs often carry credentials, and AzureRM does
// not mark either as sensitive. Only a refresh returns them.
func (g *ContainerGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "azurerm_container_registry" {
			completeObjects(r.Item["network_rule_set"], map[string]any{"ip_rule": []any{}})
		}
	}
	var err error
	g.Resources = slices.DeleteFunc(g.Resources, func(r terraformutils.Resource) bool {
		if r.InstanceInfo.Type != "azurerm_container_registry_webhook" || !credentialWebhook(r.InstanceState.Attributes) {
			return false
		}
		log.Printf("Skipping %s: its callback URL or headers may contain credentials", r.InstanceInfo.Id)
		g.CountSkipped(importreport.ReasonCredential, r.InstanceInfo.Type, r.InstanceState.ID)
		if g.selectsExactly("container_registry_webhook", r.InstanceState.ID) {
			err = importreport.WithReason(importreport.ReasonCredential, fmt.Errorf("selected %s cannot be imported without its callback credentials", r.InstanceInfo.Id))
		}
		return true
	})
	return err
}

func credentialWebhook(attributes map[string]string) bool {
	for key := range attributes {
		if strings.HasPrefix(key, "custom_headers.") && key != "custom_headers.%" {
			return true
		}
	}
	callback, err := url.Parse(attributes["service_uri"])
	return err != nil || callback.User != nil || callback.RawQuery != "" || callback.Fragment != ""
}

func (g *ContainerGenerator) InitResources() error {
	g.shapeFilters(registryWebhookShape, "container_registry_webhook")
	functions := []func() ([]terraformutils.Resource, error){
		g.listAndAddForContainerGroup,
		g.listAndAddForContainerRegistry,
	}

	for _, f := range functions {
		resources, err := f()
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)
	}

	return nil
}
