// SPDX-License-Identifier: Apache-2.0

package yandex

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/yandex-cloud/go-genproto/yandex/cloud/vpc/v1"
	ycsdk "github.com/yandex-cloud/go-sdk/v2"
)

type NetworkGenerator struct {
	YandexService
}

func (g *NetworkGenerator) loadNetworks(sdk *ycsdk.SDK, folderID string) ([]*vpc.Network, error) {
	client := vpc.NewNetworkServiceClient(yandexGRPCClient(sdk))
	req := &vpc.ListNetworksRequest{FolderId: folderID, PageSize: defaultPageSize}
	var networks []*vpc.Network
	for {
		resp, err := client.List(context.Background(), req)
		if err != nil {
			return nil, err
		}

		networks = append(networks, resp.GetNetworks()...)

		req.PageToken = resp.GetNextPageToken()
		if req.PageToken == "" {
			break
		}
	}
	return networks, nil
}

func (g *NetworkGenerator) InitResources() error {
	sdk, err := g.InitSDK()
	if err != nil {
		return err
	}

	result, err := g.loadNetworks(sdk, g.Args["folder_id"].(string))
	if err != nil {
		return err
	}

	g.Resources = g.createResources(result)

	return nil
}

func (g *NetworkGenerator) createResources(networks []*vpc.Network) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, network := range networks {
		resources = append(resources, terraformutils.NewSimpleResource(
			network.GetId(),
			network.GetId(),
			"yandex_vpc_network",
			"yandex",
			[]string{}))
	}
	return resources
}
