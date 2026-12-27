package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	dbaas "github.com/ionos-cloud/sdk-go-dbaas-postgres"
)

type DBaaSPgSQLClusterGenerator struct {
	Service
}

func (g DBaaSPgSQLClusterGenerator) createResources(
	clustersList []dbaas.ClusterResponse,
) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, cluster := range clustersList {
		if cluster.Properties == nil || cluster.Properties.DisplayName == nil {
			log.Printf(
				"[WARNING] 'nil' values in the response for db cluster with ID %v, skipping this resource.\n",
				*cluster.Id,
			)
			g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
			continue
		}
		resources = append(resources, terraformutils.NewResource(
			*cluster.Id,
			*cluster.Properties.DisplayName+"-"+*cluster.Id,
			"ionoscloud_pg_cluster",
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return resources
}

func (g *DBaaSPgSQLClusterGenerator) InitResources() error {
	client := g.generateClient()
	dbaasAPIClient := client.DBaaSPgSQLApiClient
	clusters, err := helpers.AllItems(g.unreadList, dbaasAPIClient.ClustersApi.ClustersGet(context.TODO()), (*dbaas.ClusterList).GetItems, (*dbaas.ClusterList).GetLinks)
	if err != nil {
		return err
	}
	g.Resources = g.createResources(clusters)
	return nil
}
