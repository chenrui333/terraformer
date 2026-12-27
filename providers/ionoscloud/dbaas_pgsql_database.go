package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	dbaas "github.com/ionos-cloud/sdk-go-dbaas-postgres"
)

type DBaaSPgSQLDatabaseGenerator struct {
	Service
}

func (g *DBaaSPgSQLDatabaseGenerator) InitResources() error {
	client := g.generateClient()
	dbaasPgSQLClient := client.DBaaSPgSQLApiClient
	resourceType := "ionoscloud_pg_database"

	clusters, err := helpers.AllItems(g.unreadList, dbaasPgSQLClient.ClustersApi.ClustersGet(context.TODO()), (*dbaas.ClusterList).GetItems, (*dbaas.ClusterList).GetLinks)
	if err != nil {
		return err
	}
	for _, cluster := range clusters {
		databases, err := helpers.AllItems(g.unreadList, dbaasPgSQLClient.DatabasesApi.DatabasesList(context.TODO(), *cluster.Id), (*dbaas.DatabaseList).GetItems, (*dbaas.DatabaseList).GetLinks)
		if err != nil {
			return err
		}
		for _, database := range databases {
			if database.Properties == nil || database.Properties.Name == nil {
				log.Printf("[WARNING] 'nil' values in the response for PgSQL database with ID: %v, skipping this resource", *database.Id)
				g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*database.Id,
				*database.Properties.Name+"-"+*database.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{helpers.ClusterID: *cluster.Id, helpers.NameArg: *database.Properties.Name},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
