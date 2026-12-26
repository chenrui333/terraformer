// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// SSHKeyGenerator ...
type SSHKeyGenerator struct {
	IBMService
}

func (g SSHKeyGenerator) createSSHKeyResources(sshKeyID, sshKeyName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		sshKeyID,
		normalizeResourceName(sshKeyName, false),
		"ibm_is_ssh_key",
		"ibm",
		[]string{})
	return resources
}

// InitResources ...
func (g *SSHKeyGenerator) InitResources() error {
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
	keys, err := cursorPages(func(start *string) (page[vpcv1.Key], error) {
		list, _, err := vpcclient.ListKeys(&vpcv1.ListKeysOptions{Start: start})
		if err != nil || list == nil {
			return page[vpcv1.Key]{}, pageError(err)
		}
		return vpcPage(list.Keys, list.Next, list.TotalCount)
	}, func(item *vpcv1.Key) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching SSH Keys: %w", err)
	}

	for _, key := range keys {
		g.Resources = append(g.Resources, g.createSSHKeyResources(*key.ID, *key.Name))
	}
	return g.finishInventory()
}
