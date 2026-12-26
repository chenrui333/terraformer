// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// VPCGenerator ...
type VPCAddressPrefixGenerator struct {
	IBMService
}

func (g VPCAddressPrefixGenerator) createVPCAddressPrefixResources(vpcID, addPrefixID, addPrefixName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", vpcID, addPrefixID),
		normalizeResourceName(addPrefixName, false),
		"ibm_is_vpc_address_prefix",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})

	return resource
}

// InitResources ...
func (g *VPCAddressPrefixGenerator) InitResources() error {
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
	listVpcsOptions := &vpcv1.ListVpcsOptions{}
	if rg := g.Args["resource_group"].(string); rg != "" {
		rg, err = GetResourceGroupID(apiKey, rg, region)
		if err != nil {
			return fmt.Errorf("error fetching Resource Group Id %w", err)
		}
		listVpcsOptions.ResourceGroupID = &rg
	}
	vpcs, err := listVPCs(vpcclient, listVpcsOptions)
	if err != nil {
		return err
	}

	for _, vpc := range vpcs {
		prefixes, err := cursorPages(func(start *string) (page[vpcv1.AddressPrefix], error) {
			list, _, err := vpcclient.ListVPCAddressPrefixes(&vpcv1.ListVPCAddressPrefixesOptions{VPCID: vpc.ID, Start: start})
			if err != nil || list == nil {
				return page[vpcv1.AddressPrefix]{}, pageError(err)
			}
			return vpcPage(list.AddressPrefixes, list.Next, list.TotalCount)
		}, func(item *vpcv1.AddressPrefix) *string { return item.ID })
		if err != nil {
			return fmt.Errorf("listing address prefixes for VPC %s: %w", *vpc.ID, err)
		}
		for _, prefix := range prefixes {
			g.Resources = append(g.Resources, g.createVPCAddressPrefixResources(*vpc.ID, *prefix.ID, *prefix.Name))
		}
	}
	return g.finishInventory()
}

func listVPCs(client *vpcv1.VpcV1, options *vpcv1.ListVpcsOptions) ([]vpcv1.VPC, error) {
	return cursorPages(func(start *string) (page[vpcv1.VPC], error) {
		options.Start = start
		list, _, err := client.ListVpcs(options)
		if err != nil || list == nil {
			return page[vpcv1.VPC]{}, pageError(err)
		}
		return vpcPage(list.Vpcs, list.Next, list.TotalCount)
	}, func(item *vpcv1.VPC) *string { return item.ID })
}
