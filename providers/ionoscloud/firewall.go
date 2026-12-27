package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type FirewallGenerator struct {
	Service
}

func (g *FirewallGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_firewall"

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
			nics, err := helpers.AllItems(g.unreadList, cloudAPIClient.NetworkInterfacesApi.DatacentersServersNicsGet(context.TODO(), *datacenter.Id, *server.Id), (*ionoscloud.Nics).GetItems, (*ionoscloud.Nics).GetLinks)
			if err != nil {
				return err
			}
			lastNicIdx := len(nics) - 1
			for nicIdx, nic := range nics {
				firewalls, err := helpers.AllItems(g.unreadList, cloudAPIClient.FirewallRulesApi.DatacentersServersNicsFirewallrulesGet(context.TODO(), *datacenter.Id, *server.Id, *nic.Id).Depth(1), (*ionoscloud.FirewallRules).GetItems, (*ionoscloud.FirewallRules).GetLinks)
				if err != nil {
					return err
				}
				lastFirewallIdx := len(firewalls) - 1
				for firewallIdx, firewall := range firewalls {
					// Skip the last firewall rule for the last NIC since this one will be added
					// to the server separately.
					if nicIdx == lastNicIdx && firewallIdx == lastFirewallIdx {
						continue
					}
					if firewall.Properties == nil || firewall.Properties.Name == nil {
						log.Printf(
							"[WARNING] 'nil' values in the response for the firewall rule with ID %v, NIC ID: %v, server ID: %v, datacenter ID: %v, skipping this resource.\n",
							*firewall.Id,
							*nic.Id,
							*server.Id,
							*datacenter.Id,
						)
						g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
						continue
					}
					g.Resources = append(g.Resources, terraformutils.NewResource(
						*firewall.Id,
						*firewall.Properties.Name+"-"+*firewall.Id,
						resourceType,
						helpers.Ionos,
						map[string]string{helpers.DcID: *datacenter.Id, helpers.ServerID: *server.Id, helpers.NicID: *nic.Id},
						[]string{},
						map[string]interface{}{}))
				}
			}
		}
	}
	return nil
}
