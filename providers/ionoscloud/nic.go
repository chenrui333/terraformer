package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type NicGenerator struct {
	Service
}

func (g *NicGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	datacenters, err := helpers.GetAllDatacenters(g.unreadList, *cloudAPIClient)
	if err != nil {
		return err
	}
	for _, datacenter := range datacenters {
		servers, err := helpers.AllItems(g.unreadList, cloudAPIClient.ServersApi.DatacentersServersGet(context.TODO(), *datacenter.Id), (*ionoscloud.Servers).GetItems, (*ionoscloud.Servers).GetLinks)
		if err != nil {
			return err
		}
		for _, server := range servers {
			nics, err := helpers.AllItems(g.unreadList, cloudAPIClient.NetworkInterfacesApi.DatacentersServersNicsGet(context.TODO(), *datacenter.Id, *server.Id).Depth(1), (*ionoscloud.Nics).GetItems, (*ionoscloud.Nics).GetLinks)
			if err != nil {
				return err
			}
			lastNicIdx := len(nics) - 1
			for idx, nic := range nics {
				// skip the last nic from the list, as it will be added to the server separately.
				if idx == lastNicIdx {
					continue
				}
				if nic.Properties == nil || nic.Properties.Name == nil {
					log.Printf(
						"[WARNING] 'nil' values in the response for NIC with ID %v, server ID: %v, datacenter ID: %v, skipping this resource.\n",
						*nic.Id,
						*server.Id,
						*datacenter.Id,
					)
					g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
					continue
				}
				g.Resources = append(g.Resources, terraformutils.NewResource(
					*nic.Id,
					*nic.Properties.Name+"-"+*nic.Id,
					"ionoscloud_nic",
					helpers.Ionos,
					map[string]string{helpers.DcID: *datacenter.Id,
						helpers.ServerID: *server.Id},
					[]string{},
					map[string]interface{}{}))
			}
		}
	}
	return nil
}
