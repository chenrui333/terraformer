// SPDX-License-Identifier: Apache-2.0

package ns1

import (
	"net/http"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	ns1 "gopkg.in/ns1/ns1-go.v2/rest"
)

type ZoneGenerator struct {
	Ns1Service
}

func (g *ZoneGenerator) loadRecords(client *ns1.Client, records terraformutils.Selection, zoneName string) error {
	zone, resp, err := client.Zones.Get(zoneName, true)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return err
	}

	for _, record := range zone.Records {
		if !records.Emits(record.ID) {
			continue
		}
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

func (g *ZoneGenerator) loadZones(client *ns1.Client) error {
	zones, resp, err := client.Zones.List()
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return err
	}

	// A filter can also name a zone, but the ID in the state decides.
	ids := map[string]string{}
	for _, zone := range zones {
		ids[zone.Zone] = zone.ID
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

	selection := g.Selection(terraformutils.Kind{Name: "zone", Below: []terraformutils.Kind{{Name: "record"}}})
	for _, zone := range zones {
		g.Emit(selection, terraformutils.NewResource(
			zone.ID,
			zone.Zone,
			"ns1_zone",
			"ns1",
			map[string]string{"zone": zone.Zone},
			[]string{},
			map[string]interface{}{},
		))
		if !selection.Visits(zone.ID) {
			continue
		}
		if err := g.loadRecords(client, selection.Below("record", zone.ID), zone.Zone); err != nil {
			return err
		}
	}
	return nil
}

func (g *ZoneGenerator) InitResources() error {
	httpClient := &http.Client{Timeout: time.Second * 10}
	return g.loadZones(ns1.NewClient(httpClient, ns1.SetAPIKey(g.Args["api_key"].(string))))
}
