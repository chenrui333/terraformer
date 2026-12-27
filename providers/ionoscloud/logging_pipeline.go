package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	logging "github.com/ionos-cloud/sdk-go-logging"
)

type LoggingPipelineGenerator struct {
	Service
}

func (g *LoggingPipelineGenerator) InitResources() error {
	client := g.generateClient()
	loggingAPIClient := client.LoggingAPIClient
	resourceType := "ionoscloud_logging_pipeline"

	pipelines, err := helpers.AllItems(g.unreadList, loggingAPIClient.PipelinesApi.PipelinesGet(context.TODO()), (*logging.PipelineReadList).GetItems, (*logging.PipelineReadList).GetLinks)
	if err != nil {
		return err
	}
	for _, pipeline := range pipelines {
		if pipeline.Properties == nil || pipeline.Properties.Name == nil {
			log.Printf("[WARNING] 'nil' values in the response for the pipeline with ID: %v, skipping this resource", *pipeline.Id)
			g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*pipeline.Id,
			*pipeline.Properties.Name+"-"+*pipeline.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}
