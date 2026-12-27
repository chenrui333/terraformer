// SPDX-License-Identifier: Apache-2.0

package logzio

import (
	"strconv"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/logzio/logzio_terraform_client/endpoints"
)

type AlertNotificationEndpointsGenerator struct {
	LogzioService
}

// Generate Terraform Resources from Logzio API,
func (g *AlertNotificationEndpointsGenerator) InitResources() error {
	client, err := endpoints.New(g.Args["api_token"].(string), g.Args["base_url"].(string))
	if err != nil {
		return err
	}

	endpoints, err := client.ListEndpoints()
	if err != nil {
		return err
	}
	for _, endpoint := range endpoints {
		endpointID := strconv.FormatInt(int64(endpoint.Id), 10)
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			endpointID,
			createSlug(endpoint.Title+"-"+endpoint.Type+"-"+endpointID),
			"logzio_endpoint",
			"logzio",
			[]string{},
		))
	}
	return nil
}

// Logz.io returns these credentials in plain text, and the provider requires
// each of them.
func (g *AlertNotificationEndpointsGenerator) PostConvertHook() error {
	return g.SkipRefreshed(importreport.ReasonCredential, "logzio_endpoint", "its credential would be written to configuration and state", terraformutils.HoldsAny(
		"bigpanda.api_token",
		"datadog.api_key",
		"opsgenie.api_key",
		"pagerduty.service_key",
		"servicenow.password",
		"victorops.service_api_key",
	))
}
