// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var (
	// IntegrationPagerdutyAllowEmptyValues ...
	IntegrationPagerdutyAllowEmptyValues = []string{"tags."}
)

// IntegrationPagerdutyGenerator ...
type IntegrationPagerdutyGenerator struct {
	DatadogService
}

func (g *IntegrationPagerdutyGenerator) createResources(pdSubdomain string) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	resources = append(resources, g.createResource(pdSubdomain))

	return resources
}

func (g *IntegrationPagerdutyGenerator) createResource(serviceName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		serviceName,
		fmt.Sprintf("integration_pagerduty_%s", serviceName),
		"datadog_integration_pagerduty",
		"datadog",
		map[string]string{
			"individual_services": "true",
		},
		IntegrationPagerdutyAllowEmptyValues,
		map[string]interface{}{},
	)
	// Ignore services in favor of individual_services
	resource.IgnoreKeys = append(resource.IgnoreKeys, "^services$")

	return resource
}

// InitResources Generate TerraformResources from Datadog API,
// from PD Service create 1 TerraformResource.
// Need IntegrationPagerduty Subdomain as ID for terraform resource
func (g *IntegrationPagerdutyGenerator) InitResources() error {
	integration, err := g.pagerDutyIntegration()
	if err != nil {
		return err
	}
	g.Resources = g.createResources(integration.Subdomain)
	return nil
}

type pagerDutyIntegration struct {
	Subdomain string               `json:"subdomain"`
	Services  []pagerDutyServicePD `json:"services"`
}

type pagerDutyServicePD struct {
	ServiceName string `json:"service_name"`
	ServiceKey  string `json:"service_key"`
}

// The SDK has no operation for this list, but its client can wait and retry.
func (s *DatadogService) pagerDutyIntegration() (*pagerDutyIntegration, error) {
	url := s.Args["api-url"].(string) + "/api/v1/integration/pagerduty"
	ctx := s.Args["auth"].(context.Context)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("DD-API-KEY", s.Args["api-key"].(string))
	req.Header.Set("DD-APPLICATION-KEY", s.Args["app-key"].(string))

	resp, err := s.Args["datadogClient"].(*datadog.APIClient).CallAPI(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := ctx.Err(); err != nil {
		return nil, err // An interrupted wait returns the response before it.
	}

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("datadog API returned %d for PagerDuty integration", resp.StatusCode)
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, importreport.WithReason(importreport.ReasonRateLimit, err)
		}
		return nil, err
	}

	var integration pagerDutyIntegration
	if err := json.NewDecoder(resp.Body).Decode(&integration); err != nil {
		return nil, err
	}
	return &integration, nil
}
