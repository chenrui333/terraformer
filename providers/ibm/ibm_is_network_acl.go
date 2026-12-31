// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// NetworkACLGenerator ...
type NetworkACLGenerator struct {
	IBMService
}

func (g NetworkACLGenerator) createNetworkACLResources(nwaclID, nwaclName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		nwaclID,
		normalizeResourceName(nwaclName, false),
		"ibm_is_network_acl",
		"ibm",
		[]string{})
	return resources
}

// InitResources ...
func (g *NetworkACLGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return errMissingICAPIKey
	}

	vpcclient, err := newVPCClient(apiKey, region)
	if err != nil {
		return err
	}
	rg, err := resourceGroupID(apiKey, g.Args["resource_group"].(string), region)
	if err != nil {
		return err
	}
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.NetworkACL], error) {
		list, _, err := vpcclient.ListNetworkAcls(&vpcv1.ListNetworkAclsOptions{ResourceGroupID: rg, Start: start})
		if err != nil || list == nil {
			return page[vpcv1.NetworkACL]{}, pageError(err)
		}
		return vpcPage(list.NetworkAcls, list.Next, list.TotalCount)
	}, func(item *vpcv1.NetworkACL) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching Network ACLs: %w", err)
	}

	for _, nwacl := range allrecs {
		g.Resources = append(g.Resources, g.createNetworkACLResources(*nwacl.ID, *nwacl.Name))
	}
	return g.finishInventory()
}
