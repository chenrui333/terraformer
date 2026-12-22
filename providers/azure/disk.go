// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"encoding/json"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v9"
	"github.com/chenrui333/terraformer/terraformutils"
)

type DiskGenerator struct {
	AzureService
}

func (g *DiskGenerator) InitResources() error {
	ctx := context.Background()
	subscriptionID := g.Args["config"].(providerConfig).SubscriptionID
	credential := g.Args["credential"].(azcore.TokenCredential)
	clientOptions := g.Args["clientOptions"].(*arm.ClientOptions)

	client, err := armcompute.NewDisksClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}

	var disks []*armcompute.Disk
	rg := g.Args["resource_group"].(string)
	if rg != "" {
		pager := client.NewListByResourceGroupPager(rg, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			disks = append(disks, page.Value...)
		}
	} else {
		pager := client.NewListPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return err
			}
			disks = append(disks, page.Value...)
		}
	}

	disks, err = unmanaged(&g.AzureService, disks, func(r *armcompute.Disk) *string { return r.ID }, "managed_disk")
	if err != nil {
		return err
	}
	var resources []terraformutils.Resource
	for _, disk := range disks {
		resources = append(resources, terraformutils.NewSimpleResource(
			*disk.ID,
			*disk.Name,
			"azurerm_managed_disk",
			"azurerm",
			[]string{}))
	}
	g.Resources = resources
	return nil
}

// AzureRM 5.16 reads unset disk limits as zero, but validates explicit
// values as positive (at least two for max_shares). Keep the refreshed
// state intact and omit only these unset arguments from configuration.
func (g *DiskGenerator) PostConvertHook() error {
	for i := range g.Resources {
		item := g.Resources[i].Item
		for _, key := range [...]string{
			"disk_iops_read_only", "disk_iops_read_write",
			"disk_mbps_read_only", "disk_mbps_read_write",
			"max_shares", "upload_size_bytes",
		} {
			switch item[key] {
			case "0", json.Number("0"):
				delete(item, key)
			}
		}
	}
	return nil
}
