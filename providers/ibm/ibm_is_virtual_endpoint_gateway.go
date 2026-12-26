// SPDX-License-Identifier: Apache-2.0

//nolint:staticcheck // lint triage: legacy provider/API/security baseline is tracked in #175.
package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// VPEGenerator ...
type VPEGenerator struct {
	IBMService
}

func (g VPEGenerator) createVPEGatewayResources(gatewayID, gatewayName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		gatewayID,
		normalizeResourceName(gatewayName, false),
		"ibm_is_virtual_endpoint_gateway",
		"ibm",
		[]string{})
	return resources
}

func (g VPEGenerator) createVPEGatewayIPResources(gatewayID, gatewayIPID, gatewayIPName string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", gatewayID, gatewayIPID),
		normalizeResourceName(gatewayIPName, false),
		"ibm_is_virtual_endpoint_gateway_ip",
		"ibm",
		// The provider requires the gateway but does not read it back.
		map[string]string{"gateway": gatewayID},
		[]string{},
		map[string]interface{}{})
	return resources
}

// InitResources ...
func (g *VPEGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("No API key set")
	}

	isURL := GetVPCEndPoint(region)
	iamURL := GetAuthEndPoint()
	vpcoptions := &vpcv1.VpcV1Options{
		URL: isURL,
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    iamURL,
		},
	}
	vpcclient, err := vpcv1.NewVpcV1(vpcoptions)
	if err != nil {
		return err
	}

	options := &vpcv1.ListEndpointGatewaysOptions{}
	if rg := g.Args["resource_group"].(string); rg != "" {
		rg, err = GetResourceGroupID(apiKey, rg, region)
		if err != nil {
			return fmt.Errorf("error fetching Resource Group Id %w", err)
		}
		options.ResourceGroupID = &rg
	}
	gateways, err := cursorPages(func(start *string) (page[vpcv1.EndpointGateway], error) {
		options.Start = start
		list, _, err := vpcclient.ListEndpointGateways(options)
		if err != nil || list == nil {
			return page[vpcv1.EndpointGateway]{}, pageError(err)
		}
		return vpcPage(list.EndpointGateways, list.Next, list.TotalCount)
	}, func(item *vpcv1.EndpointGateway) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("listing endpoint gateways: %w", err)
	}
	for _, gateway := range gateways {
		g.Resources = append(g.Resources, g.createVPEGatewayResources(*gateway.ID, *gateway.Name))
		ips, err := cursorPages(func(start *string) (page[vpcv1.ReservedIP], error) {
			list, _, err := vpcclient.ListEndpointGatewayIps(&vpcv1.ListEndpointGatewayIpsOptions{EndpointGatewayID: gateway.ID, Start: start})
			if err != nil || list == nil {
				return page[vpcv1.ReservedIP]{}, pageError(err)
			}
			return vpcPage(list.Ips, list.Next, list.TotalCount)
		}, func(item *vpcv1.ReservedIP) *string { return item.ID })
		if err != nil {
			return fmt.Errorf("listing IPs for gateway %s: %w", *gateway.ID, err)
		}
		for _, ip := range ips {
			g.Resources = append(g.Resources, g.createVPEGatewayIPResources(*gateway.ID, *ip.ID, *ip.Name))
		}
	}
	return g.finishInventory()
}

func (g *VPEGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "ibm_is_virtual_endpoint_gateway" {
			continue
		}
		for i, gIP := range g.Resources {
			if gIP.InstanceInfo.Type != "ibm_is_virtual_endpoint_gateway_ip" {
				continue
			}
			if gIP.InstanceState.Attributes["gateway"] == r.InstanceState.Attributes["id"] {
				g.Resources[i].Item["gateway"] = "${ibm_is_virtual_endpoint_gateway." + r.ResourceName + ".id}"
			}
		}
	}

	return nil
}
