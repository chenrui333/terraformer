// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// IpsecGenerator ...
type IpsecGenerator struct {
	IBMService
}

func (g *IpsecGenerator) PostConvertHook() error {
	preferVPNPolicyLists(g.Resources, "pfs", "pfs_groups")
	return nil
}

// InitResources ...
func (g *IpsecGenerator) InitResources() error {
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
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.IPsecPolicy], error) {
		list, _, err := vpcclient.ListIpsecPolicies(&vpcv1.ListIpsecPoliciesOptions{Start: start})
		if err != nil || list == nil {
			return page[vpcv1.IPsecPolicy]{}, pageError(err)
		}
		return vpcPage(list.IpsecPolicies, list.Next, list.TotalCount)
	}, func(item *vpcv1.IPsecPolicy) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching IPSEC Policies: %w", err)
	}

	for _, policy := range allrecs {
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			*policy.ID, normalizeResourceName(*policy.Name, false), "ibm_is_ipsec_policy", "ibm", nil))
	}
	return g.finishInventory()
}
