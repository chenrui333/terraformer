package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type IPBlockGenerator struct {
	Service
}

func (g *IPBlockGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_ipblock"

	ipBlocks, err := helpers.AllItems(g.unreadList, cloudAPIClient.IPBlocksApi.IpblocksGet(context.TODO()).Depth(1), (*ionoscloud.IpBlocks).GetItems, (*ionoscloud.IpBlocks).GetLinks)
	if err != nil {
		return err
	}
	for _, ipBlock := range ipBlocks {
		if ipBlock.Properties == nil || ipBlock.Properties.Name == nil {
			log.Printf(
				"[WARNING] 'nil' values in the response for IP block with ID %v, skipping this resource.\n",
				*ipBlock.Id)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*ipBlock.Id,
			*ipBlock.Properties.Name+"-"+*ipBlock.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}
