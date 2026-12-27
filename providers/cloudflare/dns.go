// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"
	"fmt"
	"strings"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
)

type DNSGenerator struct {
	CloudflareService
}

func dnsZoneResource(zone cf.Zone) terraformutils.Resource {
	resource := terraformutils.NewResource(
		zone.ID,
		zone.Name,
		"cloudflare_zone",
		"cloudflare",
		map[string]string{
			"id": zone.ID,
		},
		[]string{},
		map[string]interface{}{},
	)
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^meta$")

	return resource
}

func dnsRecordResource(zone cf.Zone, record cf.DNSRecord) terraformutils.Resource {
	r := terraformutils.NewResource(
		record.ID,
		fmt.Sprintf("%s_%s_%s", record.Type, zone.Name, record.ID),
		"cloudflare_dns_record",
		"cloudflare",
		map[string]string{
			"zone_id": zone.ID,
			"name":    record.Name,
		},
		[]string{},
		map[string]interface{}{},
	)

	setCloudflareImportID(&r, zone.ID+"/"+record.ID)
	r.IgnoreKeys = append(r.IgnoreKeys, "^metadata")
	return r
}

func (g *DNSGenerator) InitResources() error {
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}

	return g.loadDNS(context.Background(), api)
}

func (g *DNSGenerator) loadDNS(ctx context.Context, api *cf.API) error {
	accountID := g.accountID()
	zones, err := scopedZones(ctx, api, accountID)
	if err != nil {
		return fmt.Errorf("list Cloudflare zones: %w", err)
	}

	seenZones := make(map[string]struct{}, len(zones))
	for _, zone := range zones {
		if zone.ID == "" {
			return fmt.Errorf("listed Cloudflare zone %q has no ID", zone.Name)
		}
		if _, seen := seenZones[zone.ID]; seen {
			return fmt.Errorf("duplicate Cloudflare zone ID %s", zone.ID)
		}
		seenZones[zone.ID] = struct{}{}
	}

	resources := g.Resources
	for _, zone := range zones {
		if zone.Name == "" {
			details, err := api.ZoneDetails(ctx, zone.ID)
			if err != nil {
				return fmt.Errorf("get Cloudflare zone %s: %w", zone.ID, err)
			}
			if details.ID != zone.ID || details.Name == "" || (accountID != "" && !strings.EqualFold(details.Account.ID, accountID)) {
				return fmt.Errorf("invalid Cloudflare zone details for %s", zone.ID)
			}
			zone = details
		}
		records, _, err := api.ListDNSRecords(ctx, cf.ZoneIdentifier(zone.ID), cf.ListDNSRecordsParams{})
		if err != nil {
			return fmt.Errorf("list Cloudflare DNS records for zone %s: %w", zone.ID, err)
		}
		resources = append(resources, dnsZoneResource(zone))
		seenRecords := make(map[string]struct{}, len(records))
		for _, record := range records {
			if record.ID == "" {
				return fmt.Errorf("missing DNS record ID for Cloudflare zone %s", zone.ID)
			}
			if _, seen := seenRecords[record.ID]; seen {
				return fmt.Errorf("duplicate DNS record ID %s for Cloudflare zone %s", record.ID, zone.ID)
			}
			seenRecords[record.ID] = struct{}{}
			resources = append(resources, dnsRecordResource(zone, record))
		}
	}
	g.Resources = resources
	return nil
}

func (g *DNSGenerator) PostConvertHook() error {
	// 'record' resource have 'data' and 'content' is mutual-exclude
	// delete which one have empty value
	for i, resource := range g.Resources {
		if resource.InstanceInfo.Type == "cloudflare_dns_record" {
			if val, ok := resource.Item["data"].(map[string]interface{}); ok && len(val) == 0 {
				delete(g.Resources[i].Item, "data")
			} else if ok {
				// The provider derives the content of such records.
				delete(g.Resources[i].Item, "content")
			}
			if val, ok := resource.Item["content"].(string); ok && val == "" {
				delete(g.Resources[i].Item, "content")
			}
		}
	}

	return nil
}
