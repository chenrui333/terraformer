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

// SubnetGenerator ...
type SubnetGenerator struct {
	IBMService
}

func (g SubnetGenerator) createSubnetResources(subnetID, subnetName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		subnetID,
		normalizeResourceName(subnetName, false),
		"ibm_is_subnet",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})

	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^total_ipv4_address_count$",
	)
	return resource
}

// InitResources ...
func (g *SubnetGenerator) InitResources() error {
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
	rg, err := resourceGroupID(apiKey, g.Args["resource_group"].(string), region)
	if err != nil {
		return err
	}
	allrecs, err := listVPCs(vpcclient, &vpcv1.ListVpcsOptions{ResourceGroupID: rg})
	if err != nil {
		return fmt.Errorf("error fetching vpcs: %w", err)
	}

	for _, vpc := range allrecs {
		subnets, err := listSubnets(vpcclient, &vpcv1.ListSubnetsOptions{VPCID: vpc.ID})
		if err != nil {
			return fmt.Errorf("listing subnets for VPC %s: %w", *vpc.ID, err)
		}
		for _, subnet := range subnets {
			if subnet.VPC != nil && subnet.VPC.ID != nil && *subnet.VPC.ID != *vpc.ID {
				return fmt.Errorf("subnet %s returned outside VPC %s", *subnet.ID, *vpc.ID)
			}
			g.Resources = append(g.Resources, g.createSubnetResources(*subnet.ID, *subnet.Name))
		}
	}
	return g.finishInventory()
}

func listSubnets(client *vpcv1.VpcV1, options *vpcv1.ListSubnetsOptions) ([]vpcv1.Subnet, error) {
	return cursorPages(func(start *string) (page[vpcv1.Subnet], error) {
		options.Start = start
		list, _, err := client.ListSubnets(options)
		if err != nil || list == nil {
			return page[vpcv1.Subnet]{}, pageError(err)
		}
		return vpcPage(list.Subnets, list.Next, list.TotalCount)
	}, func(item *vpcv1.Subnet) *string { return item.ID })
}
