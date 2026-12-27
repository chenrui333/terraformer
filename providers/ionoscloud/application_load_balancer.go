package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ionoscloud "github.com/ionos-cloud/sdk-go/v6"
)

type ApplicationLoadBalancerGenerator struct {
	Service
}

func (g *ApplicationLoadBalancerGenerator) InitResources() error {
	client := g.generateClient()
	cloudAPIClient := client.CloudAPIClient
	resourceType := "ionoscloud_application_loadbalancer"
	datacenters, err := helpers.GetAllDatacenters(g.unreadList, *cloudAPIClient)
	if err != nil {
		return err
	}
	for _, datacenter := range datacenters {
		applicationLoadBalancers, err := helpers.AllItems(g.unreadList, cloudAPIClient.ApplicationLoadBalancersApi.DatacentersApplicationloadbalancersGet(context.TODO(), *datacenter.Id).Depth(1), (*ionoscloud.ApplicationLoadBalancers).GetItems, (*ionoscloud.ApplicationLoadBalancers).GetLinks)
		if err != nil {
			return err
		}
		for _, applicationLoadBalancer := range applicationLoadBalancers {
			if applicationLoadBalancer.Properties == nil || applicationLoadBalancer.Properties.Name == nil {
				log.Printf(
					"[WARNING] 'nil' values in the response for application load balancer with ID %v, datacenter ID: %v, skipping this resource.\n",
					*applicationLoadBalancer.Id,
					*datacenter.Id,
				)
				g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*applicationLoadBalancer.Id,
				*applicationLoadBalancer.Properties.Name+"-"+*applicationLoadBalancer.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{helpers.DcID: *datacenter.Id},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
