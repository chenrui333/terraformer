// SPDX-License-Identifier: Apache-2.0

package mackerel

import (
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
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

// plainHeaders never carry a credential. Many monitors send Cache-Control.
var plainHeaders = []string{"accept", "accept-encoding", "accept-language", "cache-control", "content-type", "pragma", "user-agent"}

// PostConvertHook skips external monitors with any other request header.
// Mackerel returns the values, and an update without headers removes them.
func (g *MonitorGenerator) PostConvertHook() error {
	// The response times are valid only for a monitor with a service.
	g.OmitZero("mackerel_monitor",
		"external.response_time_critical",
		"external.response_time_duration",
		"external.response_time_warning",
		"service_metric.missing_duration_critical",
		"service_metric.missing_duration_warning",
	)
	return g.SkipRefreshed("mackerel_monitor", "its request headers can contain a credential, and would be written to configuration and state", func(r *terraformutils.Resource) bool {
		external, _ := r.Item["external"].([]any)
		for _, block := range external {
			fields, _ := block.(map[string]any)
			headers, _ := fields["headers"].(map[string]any)
			for name := range headers {
				if !slices.Contains(plainHeaders, strings.ToLower(name)) {
					return true
				}
			}
		}
		return false
	})
}
