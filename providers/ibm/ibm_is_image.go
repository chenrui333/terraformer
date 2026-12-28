// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// ImageGenerator ...
type ImageGenerator struct {
	IBMService
}

func (g ImageGenerator) createImageResources(imageID, imageName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		imageID,
		normalizeResourceName(imageName, false),
		"ibm_is_image",
		"ibm",
		[]string{})
	return resources
}

// InitResources ...
func (g *ImageGenerator) InitResources() error {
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
	// Public images belong to IBM. The list has them in every account.
	private := vpcv1.ListImagesOptionsVisibilityPrivateConst
	allrecs, err := cursorPages(func(start *string) (page[vpcv1.Image], error) {
		list, _, err := vpcclient.ListImages(&vpcv1.ListImagesOptions{ResourceGroupID: rg, Start: start, Visibility: &private})
		if err != nil || list == nil {
			return page[vpcv1.Image]{}, pageError(err)
		}
		return vpcPage(list.Images, list.Next, list.TotalCount)
	}, func(item *vpcv1.Image) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching Images: %w", err)
	}

	for _, image := range allrecs {
		g.Resources = append(g.Resources, g.createImageResources(*image.ID, *image.Name))
	}
	return g.finishInventory()
}
