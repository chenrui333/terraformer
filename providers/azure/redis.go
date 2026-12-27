// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/redis/armredis/v4"
	"github.com/chenrui333/terraformer/terraformutils"
)

type RedisGenerator struct {
	AzureService
}

func (g *RedisGenerator) listRedisServers() ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	ctx := context.Background()
	subscriptionID := g.Args["config"].(providerConfig).SubscriptionID
	credential := g.Args["credential"].(azcore.TokenCredential)
	clientOptions := g.Args["clientOptions"].(*arm.ClientOptions)

	client, err := armredis.NewClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}

	rg := g.Args["resource_group"].(string)
	if rg != "" {
		pager := client.NewListByResourceGroupPager(rg, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, redisServer := range page.Value {
				resources = append(resources, terraformutils.NewSimpleResource(
					*redisServer.ID,
					*redisServer.Name,
					"azurerm_redis_cache",
					g.ProviderName,
					[]string{}))
			}
		}
	} else {
		pager := client.NewListBySubscriptionPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			items, err := unmanaged(&g.AzureService, page.Value, func(r *armredis.ResourceInfo) *string { return r.ID }, "redis_cache")
			if err != nil {
				return nil, err
			}
			for _, redisServer := range items {
				resources = append(resources, terraformutils.NewSimpleResource(
					*redisServer.ID,
					*redisServer.Name,
					"azurerm_redis_cache",
					g.ProviderName,
					[]string{}))
			}
		}
	}

	return resources, nil
}

func (g *RedisGenerator) InitResources() error {
	functions := []func() ([]terraformutils.Resource, error){
		g.listRedisServers,
	}

	for _, f := range functions {
		resources, err := f()
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)
	}

	return nil
}

// PostConvertHook leaves out numbers that only some tiers have. Azure returns a
// full version such as 6.0, but AzureRM accepts only the major one.
func (g *RedisGenerator) PostConvertHook() error {
	g.OmitZero("azurerm_redis_cache", "redis_configuration.rdb_backup_frequency", "replicas_per_master", "replicas_per_primary")
	for _, r := range g.Resources {
		if version, _ := r.Item["redis_version"].(string); version != "" {
			r.Item["redis_version"], _, _ = strings.Cut(version, ".")
		}
	}
	return nil
}
