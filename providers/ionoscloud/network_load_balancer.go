package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type NetworkLoadBalancerGenerator struct {
	Service
}

func (g *NetworkLoadBalancerGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_networkloadbalancer"
	datacenters, err := helpers.GetAllDatacenters(g.unreadList, *cloudAPIClient)
	if err != nil {
		return err
	}
	for _, datacenter := range datacenters {
		networkLoadBalancers, err := helpers.AllItems(g.unreadList, cloudAPIClient.NetworkLoadBalancersApi.DatacentersNetworkloadbalancersGet(context.TODO(), *datacenter.Id).Depth(1), (*ionoscloud.NetworkLoadBalancers).GetItems, (*ionoscloud.NetworkLoadBalancers).GetLinks)
		if err != nil {
			return err
		}
		for _, networkLoadBalancer := range networkLoadBalancers {
			if networkLoadBalancer.Properties == nil || networkLoadBalancer.Properties.Name == nil {
				log.Printf(
					"[WARNING] 'nil' values in the response for network load balancer with ID %v, datacenter ID: %v, skipping this resource.\n",
					*networkLoadBalancer.Id,
					*datacenter.Id,
				)
				g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*networkLoadBalancer.Id,
				*networkLoadBalancer.Properties.Name+"-"+*networkLoadBalancer.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{helpers.DcID: *datacenter.Id},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
