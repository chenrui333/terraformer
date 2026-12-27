// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"fmt"
	"log"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV1"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var (
	// SyntheticsGlobalVariableAllowEmptyValues ...
	SyntheticsGlobalVariableAllowEmptyValues = []string{"tags."}
)

// SyntheticsGlobalVariableGenerator ...
type SyntheticsGlobalVariableGenerator struct {
	DatadogService
}

func (g *SyntheticsGlobalVariableGenerator) createResources(globalVariables []datadogV1.SyntheticsGlobalVariable) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, globalVariable := range globalVariables {
		resourceID := globalVariable.GetId()
		resources = append(resources, g.createResource(resourceID))
	}

	return resources
}

func (g *SyntheticsGlobalVariableGenerator) createResource(globalVariableID string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		globalVariableID,
		fmt.Sprintf("synthetics_global_variable_%s", globalVariableID),
		"datadog_synthetics_global_variable",
		"datadog",
		SyntheticsGlobalVariableAllowEmptyValues,
	)
}

// InitResources Generate TerraformResources from Datadog API,
// from each SyntheticsGlobalVariable create 1 TerraformResource.
// Need SyntheticsGlobalVariable ID as ID for terraform resource
func (g *SyntheticsGlobalVariableGenerator) InitResources() error {
	datadogClient := g.Args["datadogClient"].(*datadog.APIClient)
	auth := g.Args["auth"].(context.Context)
	api := datadogV1.NewSyntheticsApi(datadogClient)

	var globalVariableIDs []datadogV1.SyntheticsGlobalVariable
	for _, filter := range g.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable("synthetics_global_variable") {
			for _, v := range filter.AcceptableValues {
				resp, httpResp, err := api.GetGlobalVariable(auth, v)
				if httpResp != nil && httpResp.Body != nil {
					_ = httpResp.Body.Close()
				}
				if err != nil {
					return fmt.Errorf("get datadog synthetics global variable %s: %w", v, err)
				}
				globalVariableIDs = append(globalVariableIDs, resp)
			}
		}
	}

	if len(globalVariableIDs) == 0 {
		log.Print("Filter(Synthetics Global Variable IDs) is required for importing datadog_synthetics_global_variable resource")
		g.CountUnread(importreport.ReasonOperatorInput, "datadog_synthetics_global_variable")
		return nil
	}

	g.Resources = g.createResources(globalVariableIDs)
	return nil
}
