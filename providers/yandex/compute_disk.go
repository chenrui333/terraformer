// SPDX-License-Identifier: Apache-2.0

package yandex

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/yandex-cloud/go-genproto/yandex/cloud/compute/v1"
	ycsdk "github.com/yandex-cloud/go-sdk/v2"
)

type DiskGenerator struct {
	YandexService
}

func (g *DiskGenerator) loadDisks(sdk *ycsdk.SDK, folderID string) ([]*compute.Disk, error) {
	client := compute.NewDiskServiceClient(yandexGRPCClient(sdk))
	req := &compute.ListDisksRequest{FolderId: folderID, PageSize: defaultPageSize}
	var disks []*compute.Disk
	for {
		resp, err := client.List(context.Background(), req)
		if err != nil {
			return nil, err
		}

		disks = append(disks, resp.GetDisks()...)

		req.PageToken = resp.GetNextPageToken()
		if req.PageToken == "" {
			break
		}
	}
	return disks, nil
}

func (g *DiskGenerator) InitResources() error {
	sdk, err := g.InitSDK()
	if err != nil {
		return err
	}

	result, err := g.loadDisks(sdk, g.Args["folder_id"].(string))
	if err != nil {
		return err
	}

	g.Resources = g.createResources(result)

	return nil
}

func (g *DiskGenerator) createResources(disks []*compute.Disk) []terraformutils.Resource {
	var resources []terraformutils.Resource
	for _, disk := range disks {
		resources = append(resources, terraformutils.NewSimpleResource(
			disk.GetId(),
			disk.GetId(),
			"yandex_compute_disk",
			"yandex",
			[]string{}))
	}
	return resources
}
