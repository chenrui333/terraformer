package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	dns "github.com/ionos-cloud/sdk-go-dns"
)

type DNSRecordGenerator struct {
	Service
}

func (g *DNSRecordGenerator) InitResources() error {
	client := g.generateClient()
	dnsAPIClient := client.DNSAPIClient
	resourceType := "ionoscloud_dns_record"

	zones, err := helpers.AllItems(g.unreadList, dnsAPIClient.ZonesApi.ZonesGet(context.TODO()), (*dns.ZoneReadList).GetItems, (*dns.ZoneReadList).GetLinks)
	if err != nil {
		return err
	}
	for _, zone := range zones {
		response, _, err := dnsAPIClient.RecordsApi.ZonesRecordsGet(context.TODO(), *zone.Id).Execute()
		if err != nil {
			return err
		}
		var records []dns.RecordRead
		if response.Items != nil {
			records = *response.Items
		}
		// The list of one zone takes no offset, but the list of all records does.
		if next := response.Links.GetNext(); next != nil && *next != "" {
			records, err = helpers.AllItems(g.unreadList, dnsAPIClient.RecordsApi.RecordsGet(context.TODO()).FilterZoneId(*zone.Id), (*dns.RecordReadList).GetItems, (*dns.RecordReadList).GetLinks)
			if err != nil {
				return err
			}
		}
		for _, record := range records {
			if record.Properties == nil || record.Properties.Name == nil {
				log.Printf("[WARNING] 'nil' values in the response for DNS Record with ID: %v, Zone ID: %v, skipping this resource", *record.Id, *zone.Id)
				g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*record.Id,
				*record.Properties.Name+"-"+*record.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{helpers.ZoneID: *zone.Id},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
