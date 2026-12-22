// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"fmt"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV1"

	"github.com/chenrui333/terraformer/terraformutils"
)

var (
	// ServiceLevelObjectiveAllowEmptyValues ...
	ServiceLevelObjectiveAllowEmptyValues = []string{"tags."}
)

// ServiceLevelObjectiveGenerator ...
type ServiceLevelObjectiveGenerator struct {
	DatadogService
}

func (g *ServiceLevelObjectiveGenerator) createResources(sloList []datadogV1.ServiceLevelObjective) []terraformutils.Resource {
	resources := []terraformutils.Resource{}
	for _, slo := range sloList {
		resourceID := slo.GetId()
		resources = append(resources, g.createResource(resourceID))
	}

	return resources
}

func (g *ServiceLevelObjectiveGenerator) createResource(sloID string) terraformutils.Resource {
	return terraformutils.NewSimpleResource(
		sloID,
		fmt.Sprintf("service_level_objective_%s", sloID),
		"datadog_service_level_objective",
		"datadog",
		ServiceLevelObjectiveAllowEmptyValues,
	)
}

// InitResources Generate TerraformResources from Datadog API,
// from each service_level_objective create 1 TerraformResource.
// Need ServiceLevelObjective ID as ID for terraform resource
func (g *ServiceLevelObjectiveGenerator) InitResources() error {
	datadogClient := g.Args["datadogClient"].(*datadog.APIClient)
	auth := g.Args["auth"].(context.Context)
	api := datadogV1.NewServiceLevelObjectivesApi(datadogClient)

	// A single request returns at most 1000 objectives.
	items, cancel := api.ListSLOsWithPagination(auth)
	defer cancel()
	var slos []datadogV1.ServiceLevelObjective
	for item := range items {
		if item.Error != nil {
			return item.Error
		}
		slos = append(slos, item.Item)
	}
	g.Resources = g.createResources(slos)
	return nil
}

// PostConvertHook drops warnings that were never set. The provider reads them
// as zero, which would be a warning below the target.
func (g *ServiceLevelObjectiveGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		omitZeros(r.Item, "warning_threshold", "target_threshold")
		thresholds, _ := r.Item["thresholds"].([]interface{})
		for _, threshold := range thresholds {
			if fields, ok := threshold.(map[string]interface{}); ok {
				omitZeros(fields, "warning")
			}
		}
	}
	return nil
}

func omitZeros(item map[string]interface{}, fields ...string) {
	for _, field := range fields {
		if item[field] == "0" {
			delete(item, field)
		}
	}
}
