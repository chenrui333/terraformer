package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type LanGenerator struct {
	Service
}

func (g *LanGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	datacenters, err := helpers.GetAllDatacenters(g.unreadList, *cloudAPIClient)
	if err != nil {
		return err
	}
	for _, datacenter := range datacenters {
		lans, err := helpers.AllItems(g.unreadList, cloudAPIClient.LANsApi.DatacentersLansGet(context.TODO(), *datacenter.Id).Depth(1), (*ionoscloud.Lans).GetItems, (*ionoscloud.Lans).GetLinks)
		if err != nil {
			return err
		}
		for _, lan := range lans {
			if lan.Properties == nil || lan.Properties.Name == nil {
				log.Printf(
					"[WARNING] 'nil' values in the response for LAN with ID %v, datacenter ID: %v, skipping this resource",
					*lan.Id,
					*datacenter.Id,
				)
				g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
				continue
			}
			if lan.Properties != nil && lan.Properties.Name != nil {
				g.Resources = append(g.Resources, terraformutils.NewResource(
					*lan.Id,
					*lan.Properties.Name+"-"+*lan.Id,
					"ionoscloud_lan",
					helpers.Ionos,
					map[string]string{helpers.DcID: *datacenter.Id},
					[]string{},
					map[string]interface{}{}))
			}
		}
	}
	return nil
}
