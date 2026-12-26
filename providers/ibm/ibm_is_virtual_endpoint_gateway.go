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
	gateways, err := cursorPages(func(start *string) ([]vpcv1.EndpointGateway, string, error) {
		options.Start = start
		list, response, err := vpcclient.ListEndpointGateways(options)
		if err != nil {
			return nil, "", fmt.Errorf("error fetching endpoint gateways %w\n%s", err, response)
		}
		next, err := nextStart(list.Next)
		return list.EndpointGateways, next, err
	})
	if err != nil {
		return err
	}

	// Gateway names are unique only within a VPC, and IP names within a subnet.
	var ids, names, ipGateways, ipIDs, ipNames []string
	for _, gateway := range gateways {
		ids = append(ids, *gateway.ID)
		names = append(names, *gateway.Name)
		ips, err := cursorPages(func(start *string) ([]vpcv1.ReservedIP, string, error) {
			list, _, err := vpcclient.ListEndpointGatewayIps(&vpcv1.ListEndpointGatewayIpsOptions{EndpointGatewayID: gateway.ID, Start: start})
			if err != nil {
				return nil, "", err
			}
			next, err := nextStart(list.Next)
			return list.Ips, next, err
		})
		if err != nil {
			return fmt.Errorf("error fetching endpoint gateway ips: %w", err)
		}
		for _, ip := range ips {
			ipGateways = append(ipGateways, *gateway.ID)
			ipIDs = append(ipIDs, *ip.ID)
			ipNames = append(ipNames, *ip.Name)
		}
	}
	for i, name := range distinctNames(names, ids) {
		g.Resources = append(g.Resources, g.createVPEGatewayResources(ids[i], name))
	}
	for i, name := range distinctNames(ipNames, ipIDs) {
		g.Resources = append(g.Resources, g.createVPEGatewayIPResources(ipGateways[i], ipIDs[i], name))
	}
	return nil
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
