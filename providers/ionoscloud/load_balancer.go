package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type LoadBalancerGenerator struct {
	Service
}

func (g *LoadBalancerGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_loadbalancer"

	datacenters, err := helpers.GetAllDatacenters(g.unreadList, *cloudAPIClient)
	if err != nil {
		return err
	}
	for _, datacenter := range datacenters {
		loadBalancers, err := helpers.AllItems(g.unreadList, cloudAPIClient.LoadBalancersApi.DatacentersLoadbalancersGet(context.TODO(), *datacenter.Id).Depth(1), (*ionoscloud.Loadbalancers).GetItems, (*ionoscloud.Loadbalancers).GetLinks)
		if err != nil {
			return err
		}
		for _, loadBalancer := range loadBalancers {
			if loadBalancer.Properties == nil || loadBalancer.Properties.Name == nil {
				log.Printf(
					"[WARNING] 'nil' values in the response for load balancer with ID %v, datacenter ID: %v, skipping this resource",
					*loadBalancer.Id,
					*datacenter.Id)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*loadBalancer.Id,
				*loadBalancer.Properties.Name+"-"+*loadBalancer.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{helpers.DcID: *datacenter.Id},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
