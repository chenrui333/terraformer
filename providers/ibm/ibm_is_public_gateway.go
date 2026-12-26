// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// PublicGatewayGenerator ...
type PublicGatewayGenerator struct {
	IBMService
}

func (g PublicGatewayGenerator) createPublicGatewayResources(publicGatewayID, publicGatewayName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		publicGatewayID,
		normalizeResourceName(publicGatewayName, false),
		"ibm_is_public_gateway",
		"ibm",
		[]string{})
	return resources
}

// InitResources ...
func (g *PublicGatewayGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return errMissingICAPIKey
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
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.PublicGateway], error) {
		list, _, err := vpcclient.ListPublicGateways(&vpcv1.ListPublicGatewaysOptions{ResourceGroupID: rg, Start: start})
		if err != nil || list == nil {
			return page[vpcv1.PublicGateway]{}, pageError(err)
		}
		return vpcPage(list.PublicGateways, list.Next, list.TotalCount)
	}, func(item *vpcv1.PublicGateway) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching Public Gateways: %w", err)
	}

	for _, pg := range allrecs {
		g.Resources = append(g.Resources, g.createPublicGatewayResources(*pg.ID, *pg.Name))
	}

	return g.finishInventory()
}
