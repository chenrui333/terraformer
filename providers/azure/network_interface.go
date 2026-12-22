// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v9"
)

type NetworkInterfaceGenerator struct {
	AzureService
}

const interfaceShape = "Microsoft.Network/networkInterfaces/*"

func (g *NetworkInterfaceGenerator) InitResources() error {
	ctx := context.Background()
	subscription, group, credential, options := g.getClientArgs()
	client, err := armnetwork.NewInterfacesClient(subscription, credential, options)
	if err != nil {
		return err
	}
	var interfaces []*armnetwork.Interface
	if group != "" {
		interfaces, err = collect(ctx, client.NewListPager(group, nil), func(r armnetwork.InterfacesClientListResponse) ([]*armnetwork.Interface, *string) {
			return r.Value, r.NextLink
		})
	} else {
		interfaces, err = collect(ctx, client.NewListAllPager(nil), func(r armnetwork.InterfacesClientListAllResponse) ([]*armnetwork.Interface, *string) {
			return r.Value, r.NextLink
		})
	}
	if err != nil {
		return err
	}
	var managed map[string]bool
	if len(interfaces) != 0 {
		if managed, err = g.managedGroups(); err != nil {
			return err
		}
	}
	g.shapeFilters(interfaceShape, "network_interface")
	for _, item := range interfaces {
		id, err := armShape(*item.ID, interfaceShape)
		if err != nil {
			return err
		}
		// A private endpoint or private link service creates this interface,
		// blocks changes to it and deletes it.
		if p := item.Properties; p != nil && (p.PrivateEndpoint != nil || p.PrivateLinkService != nil) {
			continue
		}
		scope, err := ParseAzureResourceID(id)
		if err != nil {
			return err
		}
		if g.skipManaged(managed, id, scope.ResourceGroup) {
			continue
		}
		g.AppendSimpleResource(id, *item.Name, "azurerm_network_interface")
	}
	return nil
}
