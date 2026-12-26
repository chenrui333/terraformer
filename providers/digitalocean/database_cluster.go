// SPDX-License-Identifier: Apache-2.0

package digitalocean

import (
	"context"
	"fmt"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/digitalocean/godo"
)

type DatabaseClusterGenerator struct {
	DigitalOceanService
}

func (g *DatabaseClusterGenerator) loadDatabaseClusters(ctx context.Context, client *godo.Client) ([]godo.Database, error) {
	list := []godo.Database{}

	// create options. initially, these will be blank
	opt := &godo.ListOptions{}
	for {
		clusters, resp, err := client.Databases.List(ctx, opt)
		if err != nil {
			return nil, err
		}

		for _, cluster := range clusters {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				cluster.ID,
				cluster.Name,
				"digitalocean_database_cluster",
				"digitalocean",
				[]string{}))
			list = append(list, cluster)
		}

		// if we are at the last page, break out the for loop
		if resp.Links == nil || resp.Links.IsLastPage() {
			break
		}

		page, err := resp.Links.CurrentPage()
		if err != nil {
			return nil, err
		}

		// set the page we want for the next request
		opt.Page = page + 1
	}

	return list, nil
}

func (g *DatabaseClusterGenerator) loadDatabaseConnectionPools(ctx context.Context, client *godo.Client, clusterID string) error {
	// create options. initially, these will be blank
	opt := &godo.ListOptions{}
	for {
		pools, resp, err := client.Databases.ListPools(ctx, clusterID, opt)
		if err != nil {
			return err
		}

		for _, pool := range pools {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				fmt.Sprintf("%s/%s", clusterID, pool.Name),
				pool.Name,
				"digitalocean_database_connection_pool",
				"digitalocean",
				map[string]string{
					"cluster_id": clusterID,
					"name":       pool.Name,
				},
				[]string{},
				map[string]interface{}{}))
		}

		// if we are at the last page, break out the for loop
		if resp.Links == nil || resp.Links.IsLastPage() {
			break
		}

		page, err := resp.Links.CurrentPage()
		if err != nil {
			return err
		}

		// set the page we want for the next request
		opt.Page = page + 1
	}

	return nil
}

func (g *DatabaseClusterGenerator) loadDatabaseDBs(ctx context.Context, client *godo.Client, clusterID string) error {
	// create options. initially, these will be blank
	opt := &godo.ListOptions{}
	for {
		dbs, resp, err := client.Databases.ListDBs(ctx, clusterID, opt)
		if err != nil {
			return err
		}

		for _, db := range dbs {
			// skip default database created by the digitalocean database cluster
			if db.Name != "defaultdb" {
				g.Resources = append(g.Resources, terraformutils.NewResource(
					db.Name,
					db.Name,
					"digitalocean_database_db",
					"digitalocean",
					map[string]string{
						"cluster_id": clusterID,
						"name":       db.Name,
					},
					[]string{},
					map[string]interface{}{}))
			}
		}

		// if we are at the last page, break out the for loop
		if resp.Links == nil || resp.Links.IsLastPage() {
			break
		}

		page, err := resp.Links.CurrentPage()
		if err != nil {
			return err
		}

		// set the page we want for the next request
		opt.Page = page + 1
	}

	return nil
}

func (g *DatabaseClusterGenerator) loadDatabaseReplicas(ctx context.Context, client *godo.Client, clusterID string) error {
	// create options. initially, these will be blank
	opt := &godo.ListOptions{}
	for {
		replicas, resp, err := client.Databases.ListReplicas(ctx, clusterID, opt)
		if err != nil {
			return err
		}

		for _, replica := range replicas {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				replica.Name,
				replica.Name,
				"digitalocean_database_replica",
				"digitalocean",
				map[string]string{
					"cluster_id": clusterID,
					"name":       replica.Name,
				},
				[]string{},
				map[string]interface{}{}))
		}

		// if we are at the last page, break out the for loop
		if resp.Links == nil || resp.Links.IsLastPage() {
			break
		}

		page, err := resp.Links.CurrentPage()
		if err != nil {
			return err
		}

		// set the page we want for the next request
		opt.Page = page + 1
	}

	return nil
}

func (g *DatabaseClusterGenerator) loadDatabaseUsers(ctx context.Context, client *godo.Client, clusterID string) error {
	// create options. initially, these will be blank
	opt := &godo.ListOptions{}
	for {
		users, resp, err := client.Databases.ListUsers(ctx, clusterID, opt)
		if err != nil {
			return err
		}

		for _, user := range users {
			// skip default user created by the digitalocean database cluster
			if user.Name != "doadmin" {
				g.Resources = append(g.Resources, terraformutils.NewResource(
					user.Name,
					user.Name,
					"digitalocean_database_user",
					"digitalocean",
					map[string]string{
						"cluster_id": clusterID,
						"name":       user.Name,
					},
					[]string{},
					map[string]interface{}{}))
			}
		}

		// if we are at the last page, break out the for loop
		if resp.Links == nil || resp.Links.IsLastPage() {
			break
		}

		page, err := resp.Links.CurrentPage()
		if err != nil {
			return err
		}

		// set the page we want for the next request
		opt.Page = page + 1
	}

	return nil
}

// Path segment that the provider puts between the cluster ID and the name in
// the ID of each type. A pool ID holds only the cluster ID and the name.
var databaseChildren = map[string]string{
	"digitalocean_database_connection_pool": "/",
	"digitalocean_database_db":              "/database/",
	"digitalocean_database_replica":         "/replicas/",
	"digitalocean_database_user":            "/user/",
}

// InitialCleanup separates children that have one name in several clusters.
// They get the ID that the provider creates. Names that are unique in this
// inventory keep the short ID. An ID filter can use Terraformer's short ID or
// the provider's ID of either.
func (g *DatabaseClusterGenerator) InitialCleanup() {
	type child struct{ kind, name string }
	first, shared := map[child]string{}, map[child]bool{}
	for _, r := range g.Resources {
		if _, ok := databaseChildren[r.InstanceInfo.Type]; !ok {
			continue
		}
		key, cluster := child{r.InstanceInfo.Type, r.InstanceState.Attributes["name"]}, r.InstanceState.Attributes["cluster_id"]
		if other, seen := first[key]; !seen {
			first[key] = cluster
		} else if other != cluster {
			shared[key] = true
		}
	}
	// The shared filter compares only the final ID. Compare every form here,
	// because an untyped short ID can also name a child of another type.
	selected := g.Resources[:0]
	for _, r := range g.Resources {
		ids := []string{r.InstanceState.ID}
		if separator, ok := databaseChildren[r.InstanceInfo.Type]; ok {
			name, cluster := r.InstanceState.Attributes["name"], r.InstanceState.Attributes["cluster_id"]
			id := cluster + separator + name
			ids = append(ids, id)
			if shared[child{r.InstanceInfo.Type, name}] {
				r.InstanceState.ID = id
			}
		}
		if !slices.ContainsFunc(g.Filter, func(f terraformutils.ResourceFilter) bool {
			return f.FieldPath == "id" && f.IsApplicable(r.ServiceName()) &&
				!slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(f.AcceptableValues, id) })
		}) {
			selected = append(selected, r)
		}
	}
	g.Resources = selected
}

// PostRefreshCleanup adds the cluster ID to addresses that children share.
func (g *DatabaseClusterGenerator) PostRefreshCleanup() {
	g.Service.PostRefreshCleanup()
	g.separateAddresses(func(r *terraformutils.Resource) string {
		attributes := r.InstanceState.Attributes
		return terraformutils.TfSanitize(attributes["cluster_id"] + "/" + attributes["name"])
	})
}

func (g *DatabaseClusterGenerator) InitResources() error {
	client := g.generateClient()
	clusters, err := g.loadDatabaseClusters(context.TODO(), client)
	if err != nil {
		return err
	}
	for _, cluster := range clusters {
		err := g.loadDatabaseConnectionPools(context.TODO(), client, cluster.ID)
		if err != nil {
			return err
		}
		err = g.loadDatabaseDBs(context.TODO(), client, cluster.ID)
		if err != nil {
			return err
		}
		err = g.loadDatabaseReplicas(context.TODO(), client, cluster.ID)
		if err != nil {
			return err
		}
		err = g.loadDatabaseUsers(context.TODO(), client, cluster.ID)
		if err != nil {
			return err
		}
	}
	return nil
}
