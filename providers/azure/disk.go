// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"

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

// PostConvertHook leaves out disk limits that are not set. AzureRM validates
// them as positive, and max_shares as at least two.
func (g *DiskGenerator) PostConvertHook() error {
	g.OmitZero("azurerm_managed_disk", "disk_iops_read_only", "disk_iops_read_write",
		"disk_mbps_read_only", "disk_mbps_read_write", "max_shares", "upload_size_bytes")
	return nil
}
