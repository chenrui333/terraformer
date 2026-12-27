package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type VolumeGenerator struct {
	Service
}

func (g *VolumeGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	datacenters, err := helpers.GetAllDatacenters(g.unreadList, *cloudAPIClient)
	if err != nil {
		return err
	}
	for _, datacenter := range datacenters {
		servers, err := helpers.AllItems(g.unreadList, cloudAPIClient.ServersApi.DatacentersServersGet(context.TODO(), *datacenter.Id).Depth(1), (*ionoscloud.Servers).GetItems, (*ionoscloud.Servers).GetLinks)
		if err != nil {
			return err
		}
		for _, server := range servers {
			volumes, err := helpers.AllItems(g.unreadList, cloudAPIClient.ServersApi.DatacentersServersVolumesGet(context.TODO(), *datacenter.Id, *server.Id).Depth(1), (*ionoscloud.AttachedVolumes).GetItems, (*ionoscloud.AttachedVolumes).GetLinks)
			if err != nil {
				return err
			}
			for _, volume := range volumes {
				if volume.Properties == nil || volume.Properties.Name == nil {
					log.Printf(
						"[WARNING] 'nil' values in the response for volume with ID %v, server ID: %v, datacenter ID: %v, skipping this resource.\n",
						*volume.Id,
						*server.Id,
						*datacenter.Id,
					)
					g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
					continue
				}
				// bootVolume will be included in the server
				if server.Properties.BootVolume != nil && *server.Properties.BootVolume.Id != *volume.Id {
					g.Resources = append(g.Resources, terraformutils.NewResource(
						*volume.Id,
						*volume.Properties.Name+"-"+*volume.Id,
						"ionoscloud_volume",
						helpers.Ionos,
						map[string]string{helpers.DcID: *datacenter.Id,
							helpers.ServerID: *server.Id},
						[]string{},
						map[string]interface{}{}))
				}
			}
		}
	}
	return nil
}
