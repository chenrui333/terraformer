package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	dns "github.com/ionos-cloud/sdk-go-dns"
)

type DNSZoneGenerator struct {
	Service
}

func (g *DNSZoneGenerator) InitResources() error {
	client := g.generateClient()
	dnsAPIClient := client.DNSAPIClient
	resourceType := "ionoscloud_dns_zone"

	zones, err := helpers.AllItems(g.unreadList, dnsAPIClient.ZonesApi.ZonesGet(context.TODO()), (*dns.ZoneReadList).GetItems, (*dns.ZoneReadList).GetLinks)
	if err != nil {
		return err
	}
	for _, zone := range zones {
		if zone.Properties == nil || zone.Properties.ZoneName == nil {
			log.Printf("[WARNING] 'nil' values in the response for the DNS Zone with ID: %v, skipping this resource", *zone.Id)
			g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*zone.Id,
			*zone.Properties.ZoneName+"-"+*zone.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}
