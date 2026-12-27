// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV1"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var (
	// MonitorAllowEmptyValues ...
	MonitorAllowEmptyValues = []string{"tags.", "message"}
)

// MonitorGenerator ...
type MonitorGenerator struct {
	DatadogService
}

func (g *MonitorGenerator) createResource(monitorID string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		monitorID,
		fmt.Sprintf("monitor_%s", monitorID),
		"datadog_monitor",
		"datadog",
		MonitorAllowEmptyValues,
	)
}

// InitResources Generate TerraformResources from Datadog API,
// from each monitor create 1 TerraformResource.
// Need Monitor ID as ID for terraform resource
func (g *MonitorGenerator) InitResources() error {
	return initMonitorResources(&g.DatadogService, "monitor", g.createResource)
}

func initMonitorResources(service *DatadogService, name string, create func(string) terraformutils.Resource) error {
	api := datadogV1.NewMonitorsApi(service.Args["datadogClient"].(*datadog.APIClient))
	auth := service.Args["auth"].(context.Context)
	var resources []terraformutils.Resource
	add := func(m *datadogV1.Monitor) error {
		if m.GetId() <= 0 || m.GetType() == "" {
			return errors.New("datadog: missing monitor ID or type")
		}
		id := strconv.FormatInt(m.GetId(), 10)
		// Synthetics owns these even when explicitly requested by ID.
		if m.GetType() == datadogV1.MONITORTYPE_SYNTHETICS_ALERT {
			service.CountSkipped(importreport.ReasonProviderManaged, "datadog_"+name, id)
			return nil
		}
		resources = append(resources, create(id))
		return nil
	}

	if ids := definitionIDs(service.Filter, name); ids != nil {
		for _, id := range ids {
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil || n <= 0 || strconv.FormatInt(n, 10) != id {
				return errors.New("datadog: expected a positive decimal monitor ID")
			}
			m, resp, err := api.GetMonitor(auth, n)
			closeDatadogResponseBody(resp)
			if err != nil {
				return err
			}
			if m.GetId() != n {
				return errors.New("datadog: monitor ID does not match requested ID")
			}
			if err := add(&m); err != nil {
				return err
			}
		}
		service.Resources = resources
		return nil
	}

	const pageSize = 1000
	params := datadogV1.NewListMonitorsOptionalParameters().WithPageSize(pageSize)
	for _, f := range service.Filter {
		// Comma-separated Datadog tags are conjunctive. Terraformer allows
		// alternatives within a filter; leave those to post-refresh cleanup.
		if f.FieldPath == "tags" && f.IsApplicable(name) && len(f.AcceptableValues) == 1 && !strings.Contains(f.AcceptableValues[0], ",") {
			params.WithMonitorTags(f.AcceptableValues[0])
			break
		}
	}
	for page := int64(0); ; page++ {
		monitors, resp, err := api.ListMonitors(auth, *params.WithPage(page))
		closeDatadogResponseBody(resp)
		if err != nil {
			return err
		}
		for i := range monitors {
			if err := add(&monitors[i]); err != nil {
				return err
			}
		}
		if len(monitors) < pageSize {
			service.Resources = resources
			return nil
		}
	}
}
