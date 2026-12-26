// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// VPNGatewayGenerator ...
type VPNGatewayGenerator struct {
	IBMService
}

func (g VPNGatewayGenerator) createVPNGatewayResources(vpngwID, vpngwName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		vpngwID,
		normalizeResourceName(vpngwName, false),
		"ibm_is_vpn_gateway",
		"ibm",
		[]string{})
	return resources
}

// InitResources discovers VPN gateways without their connections.
// Connections require preshared_key, which the provider can return in cleartext.
func (g *VPNGatewayGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("no API key set")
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
	rg, err := resourceGroupID(apiKey, g.Args["resource_group"].(string), region)
	if err != nil {
		return err
	}
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.VPNGatewayIntf], error) {
		list, _, err := vpcclient.ListVPNGateways(&vpcv1.ListVPNGatewaysOptions{ResourceGroupID: rg, Start: start})
		if err != nil || list == nil {
			return page[vpcv1.VPNGatewayIntf]{}, pageError(err)
		}
		return vpcPage(list.VPNGateways, list.Next, list.TotalCount)
	}, vpnGatewayID)
	if err != nil {
		return fmt.Errorf("error fetching VPN Gateways: %w", err)
	}

	for _, gw := range allrecs {
		vpngw := gw.(*vpcv1.VPNGateway)
		g.Resources = append(g.Resources, g.createVPNGatewayResources(*vpngw.ID, *vpngw.Name))
	}
	return g.finishInventory()
}

func vpnGatewayID(item *vpcv1.VPNGatewayIntf) *string {
	if gateway, ok := (*item).(*vpcv1.VPNGateway); ok && gateway != nil {
		return gateway.ID
	}
	return nil
}
