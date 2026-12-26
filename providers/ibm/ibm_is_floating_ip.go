// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// FloatingIPGenerator ...
type FloatingIPGenerator struct {
	IBMService
}

func (g FloatingIPGenerator) createFloatingIPResources(fipID, fipName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		fipID,
		normalizeResourceName(fipName, false),
		"ibm_is_floating_ip",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})

	// Conflict parameters
	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^zone$",
	)
	return resource
}

// InitResources ...
func (g *FloatingIPGenerator) InitResources() error {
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
	allrecs, err := listFloatingIps(vpcclient, &vpcv1.ListFloatingIpsOptions{ResourceGroupID: rg})
	if err != nil {
		return fmt.Errorf("error fetching Floating IPs: %w", err)
	}

	for _, fip := range allrecs {
		if fip.Target != nil {
			g.Resources = append(g.Resources, g.createFloatingIPResources(*fip.ID, *fip.Name))
		}
	}

	return g.finishInventory()
}

func listFloatingIps(client *vpcv1.VpcV1, options *vpcv1.ListFloatingIpsOptions) ([]vpcv1.FloatingIP, error) {
	return cursorPages(func(start *string) (page[vpcv1.FloatingIP], error) {
		options.Start = start
		list, _, err := client.ListFloatingIps(options)
		if err != nil || list == nil {
			return page[vpcv1.FloatingIP]{}, pageError(err)
		}
		return vpcPage(list.FloatingIps, list.Next, list.TotalCount)
	}, func(item *vpcv1.FloatingIP) *string { return item.ID })
}
