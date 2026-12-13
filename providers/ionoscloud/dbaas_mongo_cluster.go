// SPDX-License-Identifier: Apache-2.0

package ionoscloud

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strconv"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/google/uuid"
	mongo "github.com/ionos-cloud/sdk-go-dbaas-mongo"
)

type DBaaSMongoClusterGenerator struct {
	Service
}

func (g *DBaaSMongoClusterGenerator) InitResources() error {
	api := g.generateClient().DBaaSMongoAPIClient.ClustersApi
	ctx := context.Background()
	for _, filter := range g.Filter {
		if filter.ServiceName != "mongo_cluster" || filter.FieldPath != "id" {
			continue
		}
		// Filters intersect during InitialCleanup. One typed ID set is enough
		// to restrict discovery without requiring permission to list clusters.
		for _, id := range filter.AcceptableValues {
			if len(id) != 36 || uuid.Validate(id) != nil {
				return errors.New("ionoscloud: mongo_cluster filters require bare cluster UUIDs")
			}
			cluster, _, err := api.ClustersFindById(ctx, id).Execute()
			if err != nil {
				return err
			}
			if err := g.addCluster(cluster); err != nil {
				return err
			}
		}
		return nil
	}

	var offset int32
	for {
		page, _, err := api.ClustersGet(ctx).Offset(offset).Execute()
		if err != nil {
			return err
		}
		if page.Items == nil {
			return errors.New("ionoscloud: missing MongoDB cluster list")
		}
		for _, cluster := range *page.Items {
			if err := g.addCluster(cluster); err != nil {
				return err
			}
		}
		if page.Links == nil || page.Links.Next == nil || *page.Links.Next == "" {
			return nil
		}
		// Keep the configured API origin; only the offset comes from the link.
		next, err := url.Parse(*page.Links.Next)
		if err != nil {
			return errors.New("ionoscloud: invalid MongoDB cluster pagination link")
		}
		n, err := strconv.ParseInt(next.Query().Get("offset"), 10, 32)
		if err != nil || n <= int64(offset) {
			return errors.New("ionoscloud: invalid MongoDB cluster pagination offset")
		}
		offset = int32(n)
	}
}

func (g *DBaaSMongoClusterGenerator) addCluster(cluster mongo.ClusterResponse) error {
	if cluster.Id == nil || *cluster.Id == "" || cluster.Metadata == nil || cluster.Metadata.State == nil {
		return errors.New("ionoscloud: MongoDB cluster missing ID or state")
	}
	if *cluster.Metadata.State != mongo.STATE_AVAILABLE {
		log.Printf("ionoscloud: skipping MongoDB cluster %s in state %s", *cluster.Id, *cluster.Metadata.State)
		return nil
	}
	props := cluster.Properties
	if props == nil || props.DisplayName == nil || props.Location == nil || *props.Location == "" {
		return fmt.Errorf("ionoscloud: MongoDB cluster %s missing name or location", *cluster.Id)
	}
	// The provider chooses the client by location and reads by bare ID.
	g.Resources = append(g.Resources, terraformutils.NewResource(
		*cluster.Id, *props.DisplayName+"-"+*cluster.Id, "ionoscloud_mongo_cluster", helpers.Ionos,
		map[string]string{"location": *props.Location}, nil, nil))
	return nil
}

func (g *DBaaSMongoClusterGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		// Read can return the effective sizing of a template. These fields
		// conflict with template_id in configuration, but belong in state.
		if r.InstanceState.Attributes["template_id"] != "" {
			delete(r.Item, "cores")
			delete(r.Item, "ram")
			delete(r.Item, "storage_size")
			delete(r.Item, "storage_type")
		}
	}
	return nil
}
