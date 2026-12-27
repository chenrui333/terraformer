// SPDX-License-Identifier: Apache-2.0

package linode

import (
	"context"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/linode/linodego/v3"
)

type ImageGenerator struct {
	LinodeService
}

func (g ImageGenerator) createResources(imageList []linodego.Image) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, image := range imageList {
		resources = append(resources, terraformutils.NewSimpleResource(
			image.ID,
			image.ID,
			"linode_image",
			"linode",
			[]string{}))
	}
	return resources
}

// ownedImages omits the images of Linode and of accounts that share theirs.
// Linode lists them with the account's own images.
func (g *ImageGenerator) ownedImages(images []linodego.Image) ([]linodego.Image, error) {
	owned := images[:0]
	for _, image := range images {
		if image.IsPublic || strings.HasPrefix(image.ID, "shared/") {
			if err := g.SkipResource(importreport.ReasonOwnership, "linode_image", image.ID, "this account does not own it"); err != nil {
				return nil, err
			}
			continue
		}
		owned = append(owned, image)
	}
	return owned, nil
}

func (g *ImageGenerator) InitResources() error {
	client, err := g.generateClient()
	if err != nil {
		return err
	}
	output, err := client.ListImages(context.Background(), nil)
	if err != nil {
		return err
	}
	output, err = g.ownedImages(output)
	if err != nil {
		return err
	}
	g.Resources = g.createResources(output)
	return nil
}
