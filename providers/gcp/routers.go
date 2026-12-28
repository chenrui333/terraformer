// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/compute/v1"
)

const (
	computeRouter = "compute_router"
	routerNat     = "compute_router_nat"
)

type RoutersGenerator struct {
	GCPService
}

// kinds lists the types that the filters select.
func (g *RoutersGenerator) kinds() []string {
	return slices.DeleteFunc([]string{computeRouter, routerNat}, func(kind string) bool { return !g.selects(kind, computeRouter, routerNat) })
}

// The router API returns NAT gateways inline, but Terraform manages each as a
// separate resource. google_compute_router has no argument for them.
func (g RoutersGenerator) createResources(ctx context.Context, list *compute.RoutersListCall) ([]terraformutils.Resource, error) {
	project, region := g.GetArgs()["project"].(string), g.GetArgs()["region"].(compute.Region).Name
	kinds := g.kinds()
	routers, nats := slices.Contains(kinds, computeRouter), slices.Contains(kinds, routerNat)
	var resources []terraformutils.Resource
	seen := pageTokens{}
	if err := list.Pages(ctx, func(page *compute.RouterList) error {
		for _, router := range page.Items {
			if routers {
				resources = append(resources, terraformutils.NewResource(router.Name, router.Name, "google_"+computeRouter, g.ProviderName,
					map[string]string{"name": router.Name, "project": project, "region": region}, nil, nil))
			}
			if !nats {
				continue
			}
			for _, nat := range router.Nats {
				resources = append(resources, terraformutils.NewResource(
					project+"/"+region+"/"+router.Name+"/"+nat.Name, router.Name+"/"+nat.Name, "google_"+routerNat, g.ProviderName,
					map[string]string{"name": nat.Name, "router": router.Name, "project": project, "region": region}, nil, nil))
			}
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return nil, fmt.Errorf("list routers: %w", err)
	}
	return resources, nil
}

func (g *RoutersGenerator) InitResources() error {
	ctx := context.Background()
	client, err := newComputeService(ctx)
	if err != nil {
		return err
	}
	resources, err := g.createResources(ctx, client.Routers.List(g.GetArgs()["project"].(string), g.GetArgs()["region"].(compute.Region).Name))
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}

func (g *RoutersGenerator) PostConvertHook() error {
	routers := make(map[string]string)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "google_"+computeRouter {
			routers[r.InstanceState.Attributes["name"]] = "${google_compute_router." + r.ResourceName + ".name}"
		}
	}
	for _, r := range g.Resources {
		if name, ok := r.Item["router"].(string); ok && routers[name] != "" {
			r.Item["router"] = routers[name]
		}
	}
	return nil
}
