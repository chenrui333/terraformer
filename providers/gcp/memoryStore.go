// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/api/compute/v1"
	"google.golang.org/api/redis/v1"

	"github.com/chenrui333/terraformer/terraformutils"
)

var redisAllowEmptyValues = []string{""}

var redisAdditionalFields = map[string]interface{}{}

type MemoryStoreGenerator struct {
	GCPService
}

// Run on redisInstancesList and create for each TerraformResource
func (g MemoryStoreGenerator) createResources(ctx context.Context, redisInstancesList *redis.ProjectsLocationsInstancesListCall) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	seen := pageTokens{}
	if err := redisInstancesList.Pages(ctx, func(page *redis.ListInstancesResponse) error {
		if err := unreachable("Memorystore for Redis", page.Unreachable); err != nil {
			return err
		}
		for _, obj := range page.Instances {
			t := strings.Split(obj.Name, "/")
			name := t[len(t)-1]
			resources = append(resources, terraformutils.NewResource(
				obj.Name,
				name,
				"google_redis_instance",
				g.ProviderName,
				map[string]string{
					"name":    name,
					"project": g.GetArgs()["project"].(string),
					"region":  g.GetArgs()["region"].(compute.Region).Name,
				},
				redisAllowEmptyValues,
				redisAdditionalFields,
			))
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return nil, fmt.Errorf("list redis instances: %w", err)
	}
	return resources, nil
}

// Generate TerraformResources from GCP API,
// from each redis create 1 TerraformResource
// Need Redis name as ID for terraform resource
func (g *MemoryStoreGenerator) InitResources() error {
	ctx := g.context()
	options, err := restRetries(ctx, redisAPI)
	if err != nil {
		return err
	}
	redisService, err := redis.NewService(ctx, options...)
	if err != nil {
		return err
	}

	redisInstancesList := redisService.Projects.Locations.Instances.List("projects/" + g.GetArgs()["project"].(string) + "/locations/" + g.GetArgs()["region"].(compute.Region).Name)

	resources, err := g.createResources(ctx, redisInstancesList)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}
