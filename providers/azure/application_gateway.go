// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v9"
	"github.com/chenrui333/terraformer/terraformutils"
)

type ApplicationGatewayGenerator struct {
	AzureService
}

func (g *ApplicationGatewayGenerator) InitResources() error {
	ctx := context.Background()
	subscriptionID := g.Args["config"].(providerConfig).SubscriptionID
	credential := g.Args["credential"].(azcore.TokenCredential)
	clientOptions := g.Args["clientOptions"].(*arm.ClientOptions)

	client, err := armnetwork.NewApplicationGatewaysClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}

	rg := g.Args["resource_group"].(string)
	var gateways []*armnetwork.ApplicationGateway
	if rg != "" {
		pager := client.NewListPager(rg, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			gateways = append(gateways, page.Value...)
		}
	} else {
		pager := client.NewListAllPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			gateways = append(gateways, page.Value...)
		}
	}

	gateways, err = unmanaged(&g.AzureService, gateways, func(r *armnetwork.ApplicationGateway) *string { return r.ID }, "application_gateway")
	if err != nil {
		return err
	}
	var resources []terraformutils.Resource
	for _, gw := range gateways {
		resources = append(resources, terraformutils.NewSimpleResource(
			*gw.ID,
			*gw.Name,
			"azurerm_application_gateway",
			g.ProviderName,
			[]string{}))
	}
	g.Resources = resources
	return nil
}

// PostConvertHook leaves out optional numbers that are not set. Most probes use
// the port of the backend, and the first generation has no rule priorities.
func (g *ApplicationGatewayGenerator) PostConvertHook() error {
	g.OmitZero("azurerm_application_gateway", "autoscale_configuration.max_capacity", "probe.port", "request_routing_rule.priority")
	return nil
}
