// SPDX-License-Identifier: Apache-2.0

package mackerel

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/mackerelio/mackerel-client-go"
)

// MonitorGenerator ...
type MonitorGenerator struct {
	MackerelService
}

func (g *MonitorGenerator) createResources(monitors []mackerel.Monitor) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, monitor := range monitors {
		resources = append(resources, g.createResource(monitor.MonitorID()))
	}
	return resources
}

func (g *MonitorGenerator) createResource(monitorID string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		monitorID,
		fmt.Sprintf("monitor_%s", monitorID),
		"mackerel_monitor",
		"mackerel",
		[]string{},
	)
}

// InitResources Generate TerraformResources from Mackerel API,
// from each monitor create 1 TerraformResource.
// Need Monitor ID as ID for terraform resource
func (g *MonitorGenerator) InitResources() error {
	client := g.Args["mackerelClient"].(*mackerel.Client)
	monitors, err := client.FindMonitors()
	if err != nil {
		return err
	}
	g.Resources = append(g.Resources, g.createResources(monitors)...)
	return nil
}

// PostConvertHook skips external monitors with a request header that can carry
// a credential. Mackerel returns the values, and an update without headers removes them.
func (g *MonitorGenerator) PostConvertHook() error {
	// The response times are valid only for a monitor with a service.
	g.OmitZero("mackerel_monitor",
		"external.response_time_critical",
		"external.response_time_duration",
		"external.response_time_warning",
		"service_metric.missing_duration_critical",
		"service_metric.missing_duration_warning",
	)
	return g.SkipRefreshed(importreport.ReasonCredential, "mackerel_monitor", "its request headers can contain a credential, and would be written to configuration and state", func(r *terraformutils.Resource) bool {
		return len(terraformutils.PrivateHeaders(r, "external.headers")) != 0
	})
}
