// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"

	"google.golang.org/api/dns/v1"
)

const (
	dnsZone   = "dns_managed_zone"
	dnsRecord = "dns_record_set"
)

type CloudDNSGenerator struct {
	GCPService
}

func (g CloudDNSGenerator) createZonesResources(ctx context.Context, svc *dns.Service, project string) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	zones, records := g.selects(dnsZone, dnsRecord), g.selects(dnsRecord, dnsZone)
	owners := g.values(dnsRecord, "managed_zone")
	seen := pageTokens{}
	err := svc.ManagedZones.List(project).Pages(ctx, func(page *dns.ManagedZonesListResponse) error {
		for _, zone := range page.ManagedZones {
			if zones {
				resources = append(resources, terraformutils.NewResource(zone.Name, zone.Name, "google_"+dnsZone, g.ProviderName,
					seedLabels(map[string]string{"name": zone.Name, "project": project}, zone.Labels), labelValues, nil))
			}
			if !records || !matchesValue(owners, zone.Name) {
				continue
			}
			owned, err := g.createRecordsResources(ctx, svc, project, zone)
			if err != nil {
				return err
			}
			resources = append(resources, owned...)
		}
		return seen.next(page.NextPageToken)
	})
	if err != nil {
		return nil, fmt.Errorf("list dns managed zones: %w", err)
	}
	return resources, nil
}

func (g CloudDNSGenerator) createRecordsResources(ctx context.Context, svc *dns.Service, project string, zone *dns.ManagedZone) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	seen := pageTokens{}
	err := svc.ResourceRecordSets.List(project, zone.Name).Pages(ctx, func(page *dns.ResourceRecordSetsListResponse) error {
		for _, record := range page.Rrsets {
			// Cloud DNS creates the SOA and apex NS records with the zone and
			// refuses to delete either while the zone exists.
			if record.Type == "SOA" || (record.Type == "NS" && record.Name == zone.DnsName) {
				continue
			}
			resources = append(resources, terraformutils.NewResource(
				fmt.Sprintf("%s/%s/%s", zone.Name, record.Name, record.Type),
				zone.Name+"_"+record.Name+"-"+record.Type,
				"google_"+dnsRecord, g.ProviderName,
				map[string]string{"name": record.Name, "managed_zone": zone.Name, "type": record.Type, "project": project},
				nil, nil))
		}
		return seen.next(page.NextPageToken)
	})
	if err != nil {
		return nil, fmt.Errorf("list dns records for %s: %w", zone.Name, err)
	}
	return resources, nil
}

// Generate TerraformResources from GCP API,
// create terraform resource for each zone + each record
func (g *CloudDNSGenerator) InitResources() error {
	ctx := g.context()
	options, err := restRetries(ctx, dnsAPI)
	if err != nil {
		return err
	}
	svc, err := dns.NewService(ctx, options...)
	if err != nil {
		return err
	}
	resources, err := g.createZonesResources(ctx, svc, g.GetArgs()["project"].(string))
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}

func (g *CloudDNSGenerator) PostConvertHook() error {
	zones := make(map[string]terraformutils.Resource)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "google_"+dnsZone {
			zones[r.InstanceState.ID] = r
		}
	}
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "google_"+dnsRecord {
			continue
		}
		id, _ := r.Item["managed_zone"].(string)
		zone, ok := zones[id]
		if !ok {
			continue
		}
		reference := "${google_dns_managed_zone." + zone.ResourceName
		r.Item["managed_zone"] = reference + ".name}"
		// Replace only the zone suffix. The same text can also occur earlier.
		name, _ := r.Item["name"].(string)
		suffix, _ := zone.Item["dns_name"].(string)
		if host, ok := strings.CutSuffix(name, suffix); ok && suffix != "" {
			r.Item["name"] = host + reference + ".dns_name}"
		}
	}
	return nil
}
