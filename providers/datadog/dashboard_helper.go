// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"errors"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV1"

	"github.com/chenrui333/terraformer/terraformutils"
)

func initDashboardResources(
	service *DatadogService,
	serviceName string,
	createResource func(string) terraformutils.Resource,
	createResources func([]datadogV1.DashboardSummaryDefinition) []terraformutils.Resource,
) error {
	datadogClient := service.Args["datadogClient"].(*datadog.APIClient)
	auth := service.Args["auth"].(context.Context)
	api := datadogV1.NewDashboardsApi(datadogClient)

	if ids := definitionIDs(service.Filter, serviceName); ids != nil {
		resources := make([]terraformutils.Resource, 0, len(ids))
		for _, id := range ids {
			dashboard, httpResp, err := api.GetDashboard(auth, id)
			closeDatadogResponseBody(httpResp)
			if err != nil {
				return err
			}
			if dashboard.GetId() != id {
				return errors.New("datadog: dashboard ID does not match requested ID")
			}
			resources = append(resources, createResource(id))
		}
		service.Resources = resources
		return nil
	}

	dashboards, err := listDatadogDashboards(auth, api)
	if err != nil {
		return err
	}
	service.Resources = createResources(dashboards)
	return nil
}

func listDatadogDashboards(auth context.Context, api *datadogV1.DashboardsApi) ([]datadogV1.DashboardSummaryDefinition, error) {
	pageSize := int64(100)
	items, cancel := api.ListDashboardsWithPagination(auth, *datadogV1.NewListDashboardsOptionalParameters().WithCount(pageSize))
	defer cancel()

	dashboards := []datadogV1.DashboardSummaryDefinition{}
	for item := range items {
		if item.Error != nil {
			return nil, item.Error
		}
		if item.Item.GetId() == "" {
			return nil, errors.New("datadog: missing dashboard ID")
		}
		dashboards = append(dashboards, item.Item)
	}

	return dashboards, nil
}
