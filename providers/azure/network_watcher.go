// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v9"
)

type NetworkWatcherGenerator struct {
	AzureService
}

var watcherKinds = []string{"network_watcher", "network_watcher_flow_log", "virtual_machine_packet_capture", "virtual_machine_scale_set_packet_capture"}

func (az *NetworkWatcherGenerator) listResources() ([]*armnetwork.Watcher, error) {
	subscriptionID, resourceGroup, credential, clientOptions := az.getClientArgs()
	client, err := armnetwork.NewWatchersClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	var resources []*armnetwork.Watcher
	if resourceGroup != "" {
		pager := client.NewListPager(resourceGroup, nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			resources = append(resources, page.Value...)
		}
	} else {
		pager := client.NewListAllPager(nil)
		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			resources = append(resources, page.Value...)
		}
	}
	return unmanaged(&az.AzureService, resources, func(r *armnetwork.Watcher) *string { return r.ID }, az.selectedKinds(watcherKinds...)...)
}

func (az *NetworkWatcherGenerator) appendResource(resource *armnetwork.Watcher) {
	az.AppendSimpleResource(*resource.ID, *resource.Name, "azurerm_network_watcher")
}

func (az *NetworkWatcherGenerator) appendFlowLogs(parent *armnetwork.Watcher, resourceGroupID *ResourceID) error {
	subscriptionID, _, credential, clientOptions := az.getClientArgs()
	client, err := armnetwork.NewFlowLogsClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pager := client.NewListPager(resourceGroupID.ResourceGroup, *parent.Name, nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, item := range page.Value {
			az.AppendSimpleResource(*item.ID, *item.Name, "azurerm_network_watcher_flow_log")
		}
	}
	return nil
}

func (az *NetworkWatcherGenerator) appendPacketCaptures(parent *armnetwork.Watcher, resourceGroupID *ResourceID) error {
	subscriptionID, _, credential, clientOptions := az.getClientArgs()
	client, err := armnetwork.NewPacketCapturesClient(subscriptionID, credential, clientOptions)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pager := client.NewListPager(resourceGroupID.ResourceGroup, *parent.Name, nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, item := range page.Value {
			if kind := packetCaptureType(item.Properties); kind != "" && az.selectedWatcherType(strings.TrimPrefix(kind, "azurerm_")) {
				az.AppendSimpleResource(*item.ID, *item.ID, kind)
			}
		}
	}
	return nil
}

func packetCaptureType(props *armnetwork.PacketCaptureResultProperties) string {
	// Both AzureRM readers dereference all three limits. Neither models
	// continuous captures, nor does either accept VMSS instance IDs.
	if props == nil || props.Target == nil || !validCaptureStorage(props.StorageLocation) ||
		props.BytesToCapturePerPacket == nil || props.TotalBytesPerSession == nil || props.TimeLimitInSeconds == nil ||
		*props.TimeLimitInSeconds < 1 || *props.TimeLimitInSeconds > 18000 ||
		(props.ContinuousCapture != nil && *props.ContinuousCapture) ||
		(props.ProvisioningState != nil && *props.ProvisioningState != armnetwork.ProvisioningStateSucceeded) {
		return ""
	}
	target, err := arm.ParseResourceID(*props.Target)
	if err != nil {
		return ""
	}
	switch strings.ToLower(target.ResourceType.String()) {
	case "microsoft.compute/virtualmachines":
		if props.TargetType == nil || *props.TargetType == armnetwork.PacketCaptureTargetTypeAzureVM {
			return "azurerm_virtual_machine_packet_capture"
		}
	case "microsoft.compute/virtualmachinescalesets":
		if props.TargetType == nil || *props.TargetType == armnetwork.PacketCaptureTargetTypeAzureVMSS {
			return "azurerm_virtual_machine_scale_set_packet_capture"
		}
	}
	return ""
}

func validCaptureStorage(location *armnetwork.PacketCaptureStorageLocation) bool {
	if location == nil {
		return false
	}
	// AzureRM cannot reconstruct a destination from localPath or the
	// computed storagePath. Validate both fields if both are configured.
	hasFile := location.FilePath != nil && *location.FilePath != ""
	if hasFile && !strings.HasSuffix(*location.FilePath, ".cap") {
		return false
	}
	if location.StorageID == nil || *location.StorageID == "" {
		return hasFile
	}
	id, err := arm.ParseResourceID(*location.StorageID)
	return err == nil && strings.EqualFold(id.ResourceType.String(), "Microsoft.Storage/storageAccounts")
}

func (az *NetworkWatcherGenerator) selectedWatcherType(kind string) bool {
	return az.selectedType(kind, watcherKinds...)
}

func (az *NetworkWatcherGenerator) InitResources() error {
	resources, err := az.listResources()
	if err != nil {
		return err
	}
	for _, resource := range resources {
		if az.selectedWatcherType("network_watcher") {
			az.appendResource(resource)
		}
		resourceGroupID, err := ParseAzureResourceID(*resource.ID)
		if err != nil {
			return err
		}
		if az.selectedWatcherType("network_watcher_flow_log") {
			if err := az.appendFlowLogs(resource, resourceGroupID); err != nil {
				return err
			}
		}
		if az.selectedWatcherType("virtual_machine_packet_capture") || az.selectedWatcherType("virtual_machine_scale_set_packet_capture") {
			if err := az.appendPacketCaptures(resource, resourceGroupID); err != nil {
				return err
			}
		}
	}
	return nil
}
