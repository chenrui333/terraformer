// SPDX-License-Identifier: Apache-2.0

package yandex

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/yandex-cloud/go-genproto/yandex/cloud/vpc/v1"
	ycsdk "github.com/yandex-cloud/go-sdk/v2"
)

type SubnetGenerator struct {
	YandexService
}

func (g *SubnetGenerator) loadSubnets(sdk *ycsdk.SDK, folderID string) ([]*vpc.Subnet, error) {
	client := vpc.NewSubnetServiceClient(yandexGRPCClient(sdk))
	req := &vpc.ListSubnetsRequest{FolderId: folderID, PageSize: defaultPageSize}
	return listPages(func(token string) ([]*vpc.Subnet, string, error) {
		req.PageToken = token
		resp, err := client.List(context.Background(), req)
		return resp.GetSubnets(), resp.GetNextPageToken(), err
	})
}

func (g *SubnetGenerator) InitResources() error {
	sdk, err := g.InitSDK()
	if err != nil {
		return err
	}

	result, err := g.loadSubnets(sdk, g.Args["folder_id"].(string))
	if err != nil {
		return err
	}

	g.Resources = g.createResources(result)

	return nil
}

func (g *SubnetGenerator) createResources(subnets []*vpc.Subnet) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, subnet := range subnets {
		resources = append(resources, terraformutils.NewSimpleResource(
			subnet.GetId(),
			subnet.GetId(),
			"yandex_vpc_subnet",
			"yandex",
			[]string{}))
	}
	return resources
}
