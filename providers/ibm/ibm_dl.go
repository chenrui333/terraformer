// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	dlProviderV2 "github.com/IBM/networking-go-sdk/directlinkproviderv2"
	dl "github.com/IBM/networking-go-sdk/directlinkv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// DLGenerator ...
type DLGenerator struct {
	IBMService
}

func (g DLGenerator) createDirectLinkGatewayResources(gatewayID, gatewayName string) terraformutils.Resource {
	resource := terraformutils.NewSimpleResource(
		gatewayID,
		normalizeResourceName(gatewayName, false),
		"ibm_dl_gateway",
		"ibm",
		[]string{})
	return resource
}

func (g DLGenerator) createDirectLinkVirtualConnectionResources(gatewayID, connectionID, connectionName string, dependsOn []string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", gatewayID, connectionID),
		normalizeResourceName(connectionName, false),
		"ibm_dl_virtual_connection",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resource
}

func (g DLGenerator) createDirectLinkProviderGatewayResources(providerGatewayID, providerGatewayName string) terraformutils.Resource {
	resource := terraformutils.NewSimpleResource(
		providerGatewayID,
		normalizeResourceName(providerGatewayName, false),
		"ibm_dl_provider_gateway",
		"ibm",
		[]string{})
	return resource
}

// InitResources ...
func (g *DLGenerator) InitResources() error {
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("no API key set")
	}
	dlURL := "https://directlink.cloud.ibm.com/v1"
	directlinkOptions := &dl.DirectLinkV1Options{
		URL: envFallBack([]string{"IBMCLOUD_DL_API_ENDPOINT"}, dlURL),
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    GetAuthEndPoint(),
		},
		Version: CreateVersionDate(),
	}
	dlclient, err := dl.NewDirectLinkV1(directlinkOptions)
	if err != nil {
		return err
	}
	dlclient.EnableRetries(readRetries, longestRetryWait)

	listGatewaysOptions := &dl.ListGatewaysOptions{}
	gateways, response, err := dlclient.ListGateways(listGatewaysOptions)
	if err != nil {
		return fmt.Errorf("error fetching Direct Link Gateways %w\n%s", err, response)
	}
	if gateways.Gateways != nil {
		for _, gateway := range gateways.Gateways {
			gatewayID, gatewayName, err := directLinkGatewayIDName(gateway)
			if err != nil {
				return err
			}

			g.Resources = append(g.Resources, g.createDirectLinkGatewayResources(*gatewayID, *gatewayName))
			dependsOn := []string{parentID("ibm_dl_gateway", *gatewayID)}
			listGatewayVirtualConnectionsOptions := &dl.ListGatewayVirtualConnectionsOptions{
				GatewayID: gatewayID,
			}
			connections, response, err := dlclient.ListGatewayVirtualConnections(listGatewayVirtualConnectionsOptions)
			if err != nil {
				return fmt.Errorf("error fetching Direct Link Virtual connections %w\n%s", err, response)
			}
			for _, connection := range connections.VirtualConnections {
				g.Resources = append(g.Resources, g.createDirectLinkVirtualConnectionResources(*gatewayID, *connection.ID, *connection.Name, dependsOn))
			}
		}
	}

	dlproviderURL := "https://directlink.cloud.ibm.com/provider/v2"
	dlproviderOptions := &dlProviderV2.DirectLinkProviderV2Options{
		URL: envFallBack([]string{"IBMCLOUD_DL_PROVIDER_API_ENDPOINT"}, dlproviderURL),
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    GetAuthEndPoint(),
		},
		Version: CreateVersionDate(),
	}
	dlproviderclient, err := dlProviderV2.NewDirectLinkProviderV2(dlproviderOptions)
	if err != nil {
		return err
	}
	dlproviderclient.EnableRetries(readRetries, longestRetryWait)
	return g.addProviderGateways(dlproviderclient)
}

func (g *DLGenerator) addProviderGateways(client *dlProviderV2.DirectLinkProviderV2) error {
	gateways, err := cursorPages(func(start *string) (page[dlProviderV2.ProviderGateway], error) {
		list, _, err := client.ListProviderGateways(&dlProviderV2.ListProviderGatewaysOptions{Start: start})
		if err != nil || list == nil {
			return page[dlProviderV2.ProviderGateway]{}, pageError(err)
		}
		p := page[dlProviderV2.ProviderGateway]{items: list.Gateways, total: list.TotalCount}
		if list.Next != nil {
			p.next, err = startToken(list.Next.Start, list.Next.Href)
		}
		return p, err
	}, func(item *dlProviderV2.ProviderGateway) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("listing Direct Link provider gateways: %w", err)
	}
	for _, gateway := range gateways {
		g.Resources = append(g.Resources, g.createDirectLinkProviderGatewayResources(*gateway.ID, *gateway.Name))
	}
	return g.finishInventory()
}

func directLinkGatewayIDName(gateway dl.GatewayCollectionGatewaysItemIntf) (*string, *string, error) {
	var id *string
	var name *string

	switch gateway := gateway.(type) {
	case *dl.GatewayCollectionGatewaysItem:
		id = gateway.ID
		name = gateway.Name
	case *dl.GatewayCollectionGatewaysItemGateway:
		id = gateway.ID
		name = gateway.Name
	case *dl.GatewayCollectionGatewaysItemCrossAccountGateway:
		id = gateway.ID
		name = gateway.Name
	default:
		return nil, nil, fmt.Errorf("unsupported Direct Link gateway type %T", gateway)
	}

	if id == nil || name == nil {
		return nil, nil, fmt.Errorf("direct link gateway missing id or name")
	}

	return id, name, nil
}
