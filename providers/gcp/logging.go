// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/googleapis/gax-go/v2"
	"google.golang.org/api/iterator"

	logging "cloud.google.com/go/logging/apiv2"
	"cloud.google.com/go/logging/apiv2/loggingpb"
)

var loggingAllowEmptyValues = []string{}

var loggingAdditionalFields = map[string]interface{}{}

type LoggingGenerator struct {
	GCPService
}

func (g *LoggingGenerator) loadLoggingMetrics(ctx context.Context, client *logging.MetricsClient) error {
	metricIterator := client.ListLogMetrics(ctx, &loggingpb.ListLogMetricsRequest{
		Parent: "projects/" + g.GetArgs()["project"].(string),
	}, grpcRetry(ctx), gax.WithTimeout(callTimeout))

	for {
		metric, err := metricIterator.Next()

		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			metric.Name,
			metric.Name,
			"google_logging_metric",
			g.ProviderName,
			map[string]string{
				"name":    metric.Name,
				"project": g.GetArgs()["project"].(string),
			},
			loggingAllowEmptyValues,
			loggingAdditionalFields,
		))
	}
	return nil
}

// Generate TerraformResources from GCP API
func (g *LoggingGenerator) InitResources() error {
	ctx := g.context()
	client, err := logging.NewMetricsClient(ctx)
	if err != nil {
		return err
	}
	defer client.Close()

	if err := g.loadLoggingMetrics(ctx, client); err != nil {
		return err
	}

	return nil
}
