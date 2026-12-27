// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV1"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var (
	// SyntheticsAllowEmptyValues ...
	SyntheticsAllowEmptyValues = []string{"tags."}
)

// SyntheticsTestGenerator ...
type SyntheticsTestGenerator struct {
	DatadogService
}

func (g *SyntheticsTestGenerator) createResources(syntheticsList []datadogV1.SyntheticsTestDetailsWithoutSteps) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, synthetics := range syntheticsList {
		resourceName := synthetics.GetPublicId()
		resources = append(resources, g.createResource(resourceName))
	}

	return resources
}

func (g *SyntheticsTestGenerator) createResource(syntheticsID string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		syntheticsID,
		fmt.Sprintf("synthetics_%s", syntheticsID),
		"datadog_synthetics_test",
		"datadog",
		SyntheticsAllowEmptyValues,
	)
}

// InitResources Generate TerraformResources from Datadog API,
// from each synthetics create 1 TerraformResource.
// Need Synthetics ID as ID for terraform resource
func (g *SyntheticsTestGenerator) InitResources() error {
	datadogClient := g.Args["datadogClient"].(*datadog.APIClient)
	auth := g.Args["auth"].(context.Context)
	api := datadogV1.NewSyntheticsApi(datadogClient)

	resources := []terraformutils.Resource{}
	for _, filter := range g.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable("synthetics_test") {
			for _, value := range filter.AcceptableValues {
				syntheticsTest, httpResp, err := api.GetTest(auth, value)
				if httpResp != nil && httpResp.Body != nil {
					_ = httpResp.Body.Close()
				}
				if err != nil {
					return err
				}

				resources = append(resources, g.createResource(syntheticsTest.GetPublicId()))
			}
		}
	}

	if len(resources) > 0 {
		g.Resources = resources
		return nil
	}

	// A single request returns at most 100 tests.
	items, cancel := api.ListTestsWithPagination(auth)
	defer cancel()
	var tests []datadogV1.SyntheticsTestDetailsWithoutSteps
	for item := range items {
		if item.Error != nil {
			return item.Error
		}
		tests = append(tests, item.Item)
	}
	g.Resources = g.createResources(tests)
	return nil
}

// A test reads this from a variable, which Datadog can keep secret.
// Headers can name the authentication scheme before it.
var (
	syntheticsVariable       = regexp.MustCompile(`^\{\{[^{}]+\}\}$`)
	syntheticsHeaderVariable = regexp.MustCompile(`^(?i:(?:basic|bearer|token) +)?\{\{[^{}]+\}\}$`)
)

// Datadog returns headers as text. They can authenticate a request or its
// proxy, and gRPC uses metadata in the same way.
var syntheticsHeaders = []string{
	"request_headers", "request_metadata", "request_proxy.headers",
	"api_step.request_headers", "api_step.request_metadata", "api_step.request_proxy.headers",
}

// PostConvertHook skips tests with a login. Datadog returns the credentials in
// plain text, and an update without them would remove them.
func (g *SyntheticsTestGenerator) PostConvertHook() error {
	g.OmitZero("datadog_synthetics_test",
		"options_list.monitor_priority",
		"mobile_options_list.default_step_timeout",
		"mobile_options_list.monitor_priority",
		"request_definition.e2e_queries",
		"request_definition.max_ttl",
		"request_definition.traceroute_queries",
		"api_step.request_definition.e2e_queries",
		"api_step.request_definition.max_ttl",
		"api_step.request_definition.traceroute_queries",
	)
	return g.SkipRefreshed(importreport.ReasonCredential, "datadog_synthetics_test", "its login credentials or private request headers would be written to configuration and state; use variables for them", func(r *terraformutils.Resource) bool {
		if slices.ContainsFunc(terraformutils.PrivateHeaders(r, syntheticsHeaders...), func(value string) bool {
			return value != "" && !syntheticsHeaderVariable.MatchString(value)
		}) {
			return true
		}
		for _, block := range []string{"request_basicauth.", "api_step.request_basicauth."} {
			for _, field := range []string{"access_key", "client_secret", "password", "secret", "secret_key", "session_token"} {
				for _, value := range terraformutils.WalkAndGet(block+field, r.Item) {
					if text := fmt.Sprint(value); text != "" && !syntheticsVariable.MatchString(text) {
						return true
					}
				}
			}
		}
		return false
	})
}
