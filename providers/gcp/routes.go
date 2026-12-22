// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/compute/v1"
)

type RoutesGenerator struct {
	GCPService
}

func (g RoutesGenerator) createResources(ctx context.Context, list *compute.RoutesListCall) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	seen := pageTokens{}
	if err := list.Pages(ctx, func(page *compute.RouteList) error {
		for _, route := range page.Items {
			if !staticRoute(route) {
				continue
			}
			resources = append(resources, terraformutils.NewResource(route.Name, route.Name, "google_compute_route", g.ProviderName,
				map[string]string{"name": route.Name, "project": g.GetArgs()["project"].(string)}, nil, nil))
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return nil, fmt.Errorf("list routes: %w", err)
	}
	return resources, nil
}

// Subnet, peering and hub routes belong to the subnet, peering or hub that
// created them. They have no next hop that google_compute_route can express.
func staticRoute(route *compute.Route) bool {
	return route.NextHopGateway != "" || route.NextHopIp != "" || route.NextHopInstance != "" ||
		route.NextHopIlb != "" || route.NextHopVpnTunnel != ""
}

func (g *RoutesGenerator) InitResources() error {
	ctx := context.Background()
	client, err := newComputeService(ctx)
	if err != nil {
		return err
	}
	resources, err := g.createResources(ctx, client.Routes.List(g.GetArgs()["project"].(string)))
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}
