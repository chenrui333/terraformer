// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/newrelic/newrelic-client-go/v2/pkg/synthetics"
)

const (
	simpleMonitor = "newrelic_synthetics_monitor"
	scriptMonitor = "newrelic_synthetics_script_monitor"
)

type SyntheticsGenerator struct {
	NewRelicService
}

// selectsMonitors reports whether the filters can keep a type. A filter for one
// of the two types leaves the other out.
func (g *SyntheticsGenerator) selectsMonitors(kind string) bool {
	selected := true
	for _, filter := range g.Filter {
		switch "newrelic_" + strings.TrimPrefix(filter.ServiceName, "newrelic_") {
		case kind:
			return true
		case simpleMonitor, scriptMonitor:
			selected = false
		}
	}
	return selected
}

// onlyPublicLocations also refuses a monitor without locations, because the
// provider requires one. New Relic runs its own locations in AWS.
func onlyPublicLocations(locations []string) bool {
	return len(locations) != 0 && !slices.ContainsFunc(locations, func(name string) bool { return !strings.HasPrefix(name, "AWS_") })
}

func (g *SyntheticsGenerator) createSyntheticsMonitorResources(client *apiClient) error {
	allMonitors, err := client.Synthetics.ListMonitors()
	if err != nil {
		return err
	}

	for _, monitor := range allMonitors {
		id, kind := monitor.ID, simpleMonitor
		scripted := monitor.Type == synthetics.MonitorTypes.ScriptedBrowser || monitor.Type == synthetics.MonitorTypes.APITest
		if scripted {
			// Unlike the other resource, this one reads only a GUID.
			id, kind = g.entityGUID("SYNTH|MONITOR", id), scriptMonitor
		}
		if !g.selectsMonitors(kind) {
			continue
		}
		detail := ""
		switch {
		case !scripted && monitor.Type != synthetics.MonitorTypes.Ping && monitor.Type != synthetics.MonitorTypes.Browser:
			detail = "Terraformer does not know its monitor type"
		case !onlyPublicLocations(monitor.Locations):
			detail = "it needs a public location and no private locations, which the provider does not read"
		}
		if detail != "" {
			if err := g.SkipResource(importreport.ReasonUnsupported, kind, id, detail); err != nil {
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
