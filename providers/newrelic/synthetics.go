// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/newrelic/newrelic-client-go/v2/pkg/synthetics"
)

type SyntheticsGenerator struct {
	NewRelicService
}

func (g *SyntheticsGenerator) createSyntheticsMonitorResources(client *apiClient) error {
	allMonitors, err := client.Synthetics.ListMonitors()
	if err != nil {
		return err
	}

	for _, monitor := range allMonitors {
		id, kind := monitor.ID, "newrelic_synthetics_monitor"
		switch monitor.Type {
		case synthetics.MonitorTypes.Ping, synthetics.MonitorTypes.Browser:
		case synthetics.MonitorTypes.ScriptedBrowser, synthetics.MonitorTypes.APITest:
			// Unlike the other resource, this one reads only a GUID.
			id, kind = g.entityGUID("SYNTH|MONITOR", id), "newrelic_synthetics_script_monitor"
		default:
			if err := g.SkipResource(importreport.ReasonUnsupported, kind, id, "Terraformer does not know its monitor type"); err != nil {
				return err
			}
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			id,
			fmt.Sprintf("%s-%s", normalizeResourceName(monitor.Name), monitor.ID),
			kind,
			g.ProviderName,
			[]string{}))
	}

	return nil
}

func (g *SyntheticsGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return err
	}

	err = g.createSyntheticsMonitorResources(client)
	if err != nil {
		return err
	}

	return nil
}
