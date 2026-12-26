// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// FlowLogGenerator ...
type FlowLogGenerator struct {
	IBMService
}

func (g FlowLogGenerator) createFlowLogResources(flogID, flogName string) terraformutils.Resource {
	resource := terraformutils.NewSimpleResource(
		flogID,
		normalizeResourceName(flogName, false),
		"ibm_is_flow_log",
		"ibm",
		[]string{})
	return resource
}

// InitResources ...
func (g *FlowLogGenerator) InitResources() error {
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
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.FlowLogCollector], error) {
		list, _, err := vpcclient.ListFlowLogCollectors(&vpcv1.ListFlowLogCollectorsOptions{ResourceGroupID: rg, Start: start})
		if err != nil || list == nil {
			return page[vpcv1.FlowLogCollector]{}, pageError(err)
		}
		return vpcPage(list.FlowLogCollectors, list.Next, list.TotalCount)
	}, func(item *vpcv1.FlowLogCollector) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching Flow Logs: %w", err)
	}

	for _, flog := range allrecs {
		g.Resources = append(g.Resources, g.createFlowLogResources(*flog.ID, *flog.Name))
	}
	return g.finishInventory()
}
