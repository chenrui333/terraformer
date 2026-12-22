// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/privatedns/armprivatedns/v2"
)

type PrivateDNSGenerator struct {
	AzureService
}

const (
	privateZoneShape = "Microsoft.Network/privateDnsZones/*"
	privateZoneLink  = "private_dns_zone_virtual_network_link"
)

// The zone owns its SOA record inline.
var privateRecordKinds = map[string]string{
	"A": "private_dns_a_record", "AAAA": "private_dns_aaaa_record", "CNAME": "private_dns_cname_record", "MX": "private_dns_mx_record",
	"PTR": "private_dns_ptr_record", "SRV": "private_dns_srv_record", "TXT": "private_dns_txt_record",
}

func (g *PrivateDNSGenerator) InitResources() error {
	ctx := context.Background()
	subscription, group, credential, options := g.getClientArgs()
	client, err := armprivatedns.NewPrivateZonesClient(subscription, credential, options)
	if err != nil {
		return err
	}
	records, err := armprivatedns.NewRecordSetsClient(subscription, credential, options)
	if err != nil {
		return err
	}
	links, err := armprivatedns.NewVirtualNetworkLinksClient(subscription, credential, options)
	if err != nil {
		return err
	}
	var zones []*armprivatedns.PrivateZone
	if group != "" {
		zones, err = collect(ctx, client.NewListByResourceGroupPager(group, nil), func(r armprivatedns.PrivateZonesClientListByResourceGroupResponse) ([]*armprivatedns.PrivateZone, *string) {
			return r.Value, r.NextLink
		})
	} else {
		zones, err = collect(ctx, client.NewListPager(nil), func(r armprivatedns.PrivateZonesClientListResponse) ([]*armprivatedns.PrivateZone, *string) {
			return r.Value, r.NextLink
		})
	}
	if err != nil {
		return err
	}
	// A private AKS cluster keeps its API server zone in the node group.
	var managed map[string]bool
	if len(zones) != 0 {
		if managed, err = g.managedGroups(); err != nil {
			return err
		}
	}
	kinds := recordKinds(privateRecordKinds)
	family := append([]string{"private_dns_zone", privateZoneLink}, kinds...)
	g.shapeFilters(privateZoneShape, "private_dns_zone")
	g.shapeFilters(privateZoneShape+"/virtualNetworkLinks/*", privateZoneLink)
	g.shapeFilters(privateZoneShape+"/*/*", kinds...)
	for _, zone := range zones {
		id, err := armShape(*zone.ID, privateZoneShape)
		if err != nil {
			return err
		}
		scope, err := ParseAzureResourceID(id)
		if err != nil {
			return err
		}
		if g.skipManaged(managed, id, scope.ResourceGroup) {
			continue
		}
		if g.selectedType("private_dns_zone", family...) {
			g.AppendSimpleResource(id, *zone.Name, "azurerm_private_dns_zone")
		}
		if g.wantsChildren(id, family, kinds...) {
			sets, err := collect(ctx, records.NewListPager(scope.ResourceGroup, *zone.Name, nil), func(r armprivatedns.RecordSetsClientListResponse) ([]*armprivatedns.RecordSet, *string) {
				return r.Value, r.NextLink
			})
			if err != nil {
				return err
			}
			for _, set := range sets {
				// A network link with registration writes and removes these as
				// virtual machines come and go. Users cannot edit them.
				if set.Properties != nil && set.Properties.IsAutoRegistered != nil && *set.Properties.IsAutoRegistered {
					continue
				}
				recordType := lastSegment(*set.Type)
				if kind := privateRecordKinds[recordType]; kind != "" && g.selectedType(kind, family...) {
					g.AppendSimpleResource(id+"/"+recordType+"/"+*set.Name, *set.Name, "azurerm_"+kind)
				}
			}
		}
		if g.wantsChildren(id, family, privateZoneLink) {
			found, err := collect(ctx, links.NewListPager(scope.ResourceGroup, *zone.Name, nil), func(r armprivatedns.VirtualNetworkLinksClientListResponse) ([]*armprivatedns.VirtualNetworkLink, *string) {
				return r.Value, r.NextLink
			})
			if err != nil {
				return err
			}
			for _, link := range found {
				g.AppendSimpleResource(id+"/virtualNetworkLinks/"+*link.Name, *link.Name, "azurerm_"+privateZoneLink)
			}
		}
	}
	return nil
}
