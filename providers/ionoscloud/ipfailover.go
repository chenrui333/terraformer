package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	uuid "github.com/gofrs/uuid/v3"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
)

type IPFailoverGenerator struct {
	Service
}

func (g *IPFailoverGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	datacenters, err := helpers.GetAllDatacenters(g.unreadList, *cloudAPIClient)
	resourceType := "ionoscloud_ipfailover"
	if err != nil {
		return err
	}
	for _, datacenter := range datacenters {
		lans, err := helpers.AllItems(g.unreadList, cloudAPIClient.LANsApi.DatacentersLansGet(context.TODO(), *datacenter.Id).Depth(1), (*ionoscloud.Lans).GetItems, (*ionoscloud.Lans).GetLinks)
		if err != nil {
			return err
		}
		for _, lan := range lans {
			if lan.Properties == nil || lan.Properties.IpFailover == nil {
				log.Printf(
					"[WARNING] 'nil' values in the response for LAN with ID %v, datacenter ID: %v, skipping this resource",
					*lan.Id,
					*datacenter.Id,
				)
				g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
				continue
			}
			for _, ipFailover := range *lan.Properties.IpFailover {
				// Generate the ID of the resource using the IP
				id := uuid.NewV5(uuid.NewV5(uuid.NamespaceURL, "https://github.com/ionos-cloud/terraform-provider-ionoscloud"), *ipFailover.Ip).String()
				g.Resources = append(g.Resources, terraformutils.NewResource(
					id,
					id,
					resourceType,
					helpers.Ionos,
					map[string]string{helpers.DcID: *datacenter.Id, "lan_id": *lan.Id, "ip": *ipFailover.Ip, "nicuuid": *ipFailover.NicUuid},
					[]string{},
					map[string]interface{}{}))
			}
		}
	}
	return nil
}
