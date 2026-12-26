// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/bigquery/v2"
)

var bigQueryAllowEmptyValues = []string{""}

type BigQueryGenerator struct {
	GCPService
}

// Run on datasetsList and create for each TerraformResource
func (g BigQueryGenerator) createDatasets(ctx context.Context, dataSetsList *bigquery.DatasetsListCall, bigQueryService *bigquery.Service) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	seen := pageTokens{}
	if err := dataSetsList.Pages(ctx, func(page *bigquery.DatasetList) error {
		if err := unreachable("BigQuery", page.Unreachable); err != nil {
			return err
		}
		for _, dataset := range page.Datasets {
			name := dataset.FriendlyName
			if name == "" {
				name = dataset.Id
			}
			ID := strings.Split(dataset.Id, ":")[1]
			resources = append(resources, terraformutils.NewResource(
				dataset.Id,
				name,
				"google_bigquery_dataset",
				g.ProviderName,
				map[string]string{
					"project":    g.GetArgs()["project"].(string),
					"dataset_id": ID,
				},
				bigQueryAllowEmptyValues,
				map[string]interface{}{},
			))
			tableResources, err := g.createResourcesTables(ctx, ID, bigQueryService)
			if err != nil {
				return err
			}
			resources = append(resources, tableResources...)
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return nil, fmt.Errorf("list bigquery datasets: %w", err)
	}
	return resources, nil
}

func (g *BigQueryGenerator) createResourcesTables(ctx context.Context, datasetID string, bigQueryService *bigquery.Service) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	seen := pageTokens{}
	tableList := bigQueryService.Tables.List(g.Args["project"].(string), datasetID)
	if err := tableList.Pages(ctx, func(page *bigquery.TableList) error {
		for _, table := range page.Tables {
			name := table.FriendlyName
			if name == "" {
				name = table.Id
			}
			ID := strings.Split(table.Id, ".")[1]
			resources = append(resources, terraformutils.NewResource(
				table.Id,
				name,
				"google_bigquery_table",
				g.ProviderName,
				map[string]string{
					"project":    g.GetArgs()["project"].(string),
					"table_id":   ID,
					"dataset_id": datasetID,
				},
				bigQueryAllowEmptyValues,
				map[string]interface{}{},
			))
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return nil, fmt.Errorf("list bigquery tables for %s: %w", datasetID, err)
	}
	return resources, nil
}

// InitialCleanup separates datasets or tables that share a friendly name, by
// using the ID that objects without a friendly name already have as address.
func (g *BigQueryGenerator) InitialCleanup() {
	owners, shared := map[string]string{}, map[string]bool{}
	for _, r := range g.Resources {
		address := r.InstanceInfo.Id
		if id, ok := owners[address]; !ok {
			owners[address] = r.InstanceState.ID
		} else if id != r.InstanceState.ID {
			shared[address] = true
		}
	}
	for i := range g.Resources {
		if r := &g.Resources[i]; shared[r.InstanceInfo.Id] {
			rename(r, r.InstanceState.ID)
		}
	}
	g.GCPService.InitialCleanup()
}

// Generate TerraformResources from GCP API,
func (g *BigQueryGenerator) InitResources() error {
	ctx := context.Background()
	bigQueryService, err := bigquery.NewService(ctx)
	if err != nil {
		return err
	}

	datasetsList := bigQueryService.Datasets.List(g.GetArgs()["project"].(string))

	resources, err := g.createDatasets(ctx, datasetsList, bigQueryService)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}

// PostGenerateHook for convert schema json as heredoc
func (g *BigQueryGenerator) PostConvertHook() error {
	for i, dataset := range g.Resources {
		if dataset.InstanceInfo.Type != "google_bigquery_dataset" {
			continue
		}
		if val, ok := dataset.Item["default_table_expiration_ms"].(string); ok { // TODO zero int issue
			if val == "0" {
				delete(g.Resources[i].Item, "default_table_expiration_ms")
			}
		}
		for j, table := range g.Resources {
			if table.InstanceInfo.Type != "google_bigquery_table" {
				continue
			}
			if table.InstanceState.Attributes["dataset_id"] == dataset.InstanceState.Attributes["dataset_id"] {
				g.Resources[j].Item["dataset_id"] = "${google_bigquery_dataset." + dataset.ResourceName + ".dataset_id}"
			}
		}
	}

	return nil
}
