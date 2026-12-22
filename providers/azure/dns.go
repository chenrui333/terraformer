// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/dns/armdns"
)

type DNSGenerator struct {
	AzureService
}

const dnsZoneShape = "Microsoft.Network/dnsZones/*"

// The zone owns its SOA record inline.
var dnsRecordKinds = map[string]string{
	"A": "dns_a_record", "AAAA": "dns_aaaa_record", "CAA": "dns_caa_record", "CNAME": "dns_cname_record", "MX": "dns_mx_record",
	"NS": "dns_ns_record", "PTR": "dns_ptr_record", "SRV": "dns_srv_record", "TXT": "dns_txt_record",
}

func (g *DNSGenerator) InitResources() error {
	ctx := context.Background()
	subscription, group, credential, options := g.getClientArgs()
	client, err := armdns.NewZonesClient(subscription, credential, options)
	if err != nil {
		return err
	}
	records, err := armdns.NewRecordSetsClient(subscription, credential, options)
	if err != nil {
		return err
	}
	var zones []*armdns.Zone
	if group != "" {
		zones, err = collect(ctx, client.NewListByResourceGroupPager(group, nil), func(r armdns.ZonesClientListByResourceGroupResponse) ([]*armdns.Zone, *string) {
			return r.Value, r.NextLink
		})
	} else {
		zones, err = collect(ctx, client.NewListPager(nil), func(r armdns.ZonesClientListResponse) ([]*armdns.Zone, *string) {
			return r.Value, r.NextLink
		})
	}
	if err != nil {
		return err
	}
	kinds := recordKinds(dnsRecordKinds)
	family := append([]string{"dns_zone"}, kinds...)
	zones, err = unmanaged(&g.AzureService, zones, func(r *armdns.Zone) *string { return r.ID }, g.selectedKinds(family...)...)
	if err != nil {
		return err
	}
	g.shapeFilters(dnsZoneShape, "dns_zone")
	g.shapeFilters(dnsZoneShape+"/*/*", kinds...)
	for _, zone := range zones {
		id, err := armShape(*zone.ID, dnsZoneShape)
		if err != nil {
			return err
		}
		if g.selectedType("dns_zone", family...) {
			g.AppendSimpleResource(id, *zone.Name, "azurerm_dns_zone")
		}
		if !g.wantsChildren(id, family, kinds...) {
			continue
		}
		scope, err := ParseAzureResourceID(id)
		if err != nil {
			return err
		}
		sets, err := collect(ctx, records.NewListAllByDNSZonePager(scope.ResourceGroup, *zone.Name, nil), func(r armdns.RecordSetsClientListAllByDNSZoneResponse) ([]*armdns.RecordSet, *string) {
			return r.Value, r.NextLink
		})
		if err != nil {
			return err
		}
		for _, set := range sets {
			recordType := lastSegment(*set.Type)
			// Azure creates the apex NS set with the zone and only deletes it
			// with the zone.
			if recordType == "NS" && *set.Name == "@" {
				continue
			}
			if kind := dnsRecordKinds[recordType]; kind != "" && g.selectedType(kind, family...) {
				g.AppendSimpleResource(id+"/"+recordType+"/"+*set.Name, *set.Name, "azurerm_"+kind)
			}
		}
	}
	return nil
}

func recordKinds(byType map[string]string) []string {
	kinds := make([]string, 0, len(byType))
	for _, kind := range byType {
		kinds = append(kinds, kind)
	}
	return kinds
}

func lastSegment(path string) string {
	return path[strings.LastIndexByte(path, '/')+1:]
}
