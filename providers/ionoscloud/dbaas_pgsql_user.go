package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	dbaas "github.com/ionos-cloud/sdk-go-dbaas-postgres"
)

type DBaaSPgSQLUserGenerator struct {
	Service
}

func (g *DBaaSPgSQLUserGenerator) InitResources() error {
	client := g.generateClient()
	dbaasPgSQLClient := client.DBaaSPgSQLApiClient
	resourceType := "ionoscloud_pg_user"

	clusters, err := helpers.AllItems(g.unreadList, dbaasPgSQLClient.ClustersApi.ClustersGet(context.TODO()), (*dbaas.ClusterList).GetItems, (*dbaas.ClusterList).GetLinks)
	if err != nil {
		return err
	}
	for _, cluster := range clusters {
		users, err := helpers.AllItems(g.unreadList, dbaasPgSQLClient.UsersApi.UsersList(context.TODO(), *cluster.Id), (*dbaas.UserList).GetItems, (*dbaas.UserList).GetLinks)
		if err != nil {
			return err
		}
		for _, user := range users {
			if user.Properties == nil || user.Properties.Username == nil {
				log.Printf("[WARNING] 'nil' values in the response for PgSQL user, skipping this resource")
				g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				*user.Id,
				*user.Properties.Username+"-"+*user.Id,
				resourceType,
				helpers.Ionos,
				map[string]string{helpers.ClusterID: *cluster.Id, helpers.UsernameArg: *user.Properties.Username},
				[]string{},
				map[string]interface{}{}))
		}
	}
	return nil
}
