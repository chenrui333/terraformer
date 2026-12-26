// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// VolumeGenerator ...
type VolumeGenerator struct {
	IBMService
}

func (g VolumeGenerator) createVolumeResources(volID, volName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		volID,
		normalizeResourceName(volName, false),
		"ibm_is_volume",
		"ibm",
		[]string{})
	return resources
}

// InitResources ...
func (g *VolumeGenerator) InitResources() error {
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
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.Volume], error) {
		list, _, err := vpcclient.ListVolumes(&vpcv1.ListVolumesOptions{Start: start})
		if err != nil || list == nil {
			return page[vpcv1.Volume]{}, pageError(err)
		}
		return vpcPage(list.Volumes, list.Next, list.TotalCount)
	}, func(item *vpcv1.Volume) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching Volumes: %w", err)
	}

	for _, volume := range allrecs {
		g.Resources = append(g.Resources, g.createVolumeResources(*volume.ID, *volume.Name))
	}
	return g.finishInventory()
}
