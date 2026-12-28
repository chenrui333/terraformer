// SPDX-License-Identifier: Apache-2.0

package ns1

import (
	"net/http"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	ns1 "gopkg.in/ns1/ns1-go.v2/rest"
	"gopkg.in/ns1/ns1-go.v2/rest/model/dns"
)

type ZoneGenerator struct {
	Ns1Service
}

func (g *ZoneGenerator) createZoneRecordResources(client *ns1.Client, zoneName string) error {
	zone, resp, err := client.Zones.Get(zoneName, true)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return err
	}

	for _, record := range zone.Records {
		r, recordResp, err := client.Records.Get(zoneName, record.Domain, record.Type)
		if recordResp != nil && recordResp.Body != nil {
			defer recordResp.Body.Close()
		}
		if err != nil {
			return err
		}

		g.Resources = append(g.Resources, terraformutils.NewResource(
			r.ID,
			r.ID,
			"ns1_record",
			"ns1",
			map[string]string{"zone": r.Zone, "domain": r.Domain, "type": r.Type},
			[]string{},
			map[string]interface{}{},
		))
	}

	return nil
}

func (g *ZoneGenerator) createZoneResources(client *ns1.Client, includeZones []string) error {
	var zones []*dns.Zone

	if len(includeZones) > 0 {
		for _, filter := range includeZones {
			var z *dns.Zone
			z, resp, err := client.Zones.Get(filter, false)
			if resp != nil && resp.Body != nil {
				defer resp.Body.Close()
			}
			if err != nil {
				return err
			}
			zones = append(zones, z)
		}
	} else {
		var err error
		var resp *http.Response
		zones, resp, err = client.Zones.List()
		if resp != nil && resp.Body != nil {
			defer resp.Body.Close()
		}
		if err != nil {
			return err
		}
	}

	for _, zone := range zones {
		g.Resources = append(g.Resources, terraformutils.NewResource(
			zone.ID,
			zone.Zone,
			"ns1_zone",
			"ns1",
			map[string]string{"zone": zone.Zone},
			[]string{},
			map[string]interface{}{},
		))

		if err := g.createZoneRecordResources(client, zone.Zone); err != nil {
			return err
		}
	}

	return nil
}

// loadZones reads the zones that filters select by name, or all of them. The
// API looks up a zone by name, but cleanup compares the ID in state.
func (g *ZoneGenerator) loadZones(client *ns1.Client) error {
	var names []string
	for _, filter := range g.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable("zone") {
			names = append(names, filter.AcceptableValues...)
		}
	}
	if err := g.createZoneResources(client, names); err != nil {
		return err
	}
	ids := map[string]string{}
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "ns1_zone" {
			ids[r.InstanceState.Attributes["zone"]] = r.InstanceState.ID
		}
	}
	for _, filter := range g.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable("zone") {
			continue
		}
		for i, name := range filter.AcceptableValues {
			if id := ids[name]; id != "" {
				filter.AcceptableValues[i] = id
			}
		}
	}
	return nil
}

func (g *ZoneGenerator) InitResources() error {
	httpClient := &http.Client{Timeout: time.Second * 10}
	return g.loadZones(ns1.NewClient(httpClient, ns1.SetAPIKey(g.Args["api_key"].(string))))
}
