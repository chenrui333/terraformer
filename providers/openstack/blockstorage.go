// SPDX-License-Identifier: Apache-2.0

package openstack

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/pagination"
)

const (
	volumeV3 = "openstack_blockstorage_volume_v3"
	volumeV2 = "openstack_blockstorage_volume_v2"
	volumeV1 = "openstack_blockstorage_volume_v1"
)

type BlockStorageGenerator struct {
	OpenStackService
	volumeType string
}

// Gophercloud reports "block-storage" for both v2 and v3, even when
// Keystone advertises a versioned alias. Keep the constructor and type paired.
func (g *BlockStorageGenerator) loadVolumes(provider *gophercloud.ProviderClient, eo gophercloud.EndpointOpts) error {
	for _, api := range []struct {
		resourceType string
		newClient    func(*gophercloud.ProviderClient, gophercloud.EndpointOpts) (*gophercloud.ServiceClient, error)
	}{
		{volumeV3, openstack.NewBlockStorageV3},
		{volumeV2, openstack.NewBlockStorageV2},
		{volumeV1, openstack.NewBlockStorageV1},
	} {
		client, err := api.newClient(provider, eo)
		if _, missing := errors.AsType[*gophercloud.ErrEndpointNotFound](err); missing {
			continue
		}
		if err != nil {
			return fmt.Errorf("discover %s endpoint: %w", api.resourceType, err)
		}
		g.volumeType = api.resourceType
		for i := range g.Filter {
			resourceType := "openstack_" + strings.TrimPrefix(g.Filter[i].ServiceName, "openstack_")
			if resourceType == "openstack_blockstorage" {
				resourceType = g.volumeType
			}
			switch resourceType {
			case volumeV1, volumeV2, volumeV3:
				if resourceType != g.volumeType {
					return fmt.Errorf("openstack: filter for %s does not match the selected Cinder endpoint; use %s", resourceType, g.volumeType)
				}
				g.Filter[i].ServiceName = strings.TrimPrefix(resourceType, "openstack_")
			}
		}
		return g.listVolumes(client)
	}
	return fmt.Errorf("openstack: no Cinder v3, v2 or v1 endpoint in region %q", eo.Region)
}

func (g *BlockStorageGenerator) listVolumes(client *gophercloud.ServiceClient) error {
	// v2 and v3 use the same volumes/detail list and volumes_links envelope.
	// Gophercloud v2 no longer ships the v1 volumes package.
	var list pagination.Pager
	if g.volumeType == volumeV1 {
		list = pagination.NewPager(client, client.ServiceURL("volumes"), func(r pagination.PageResult) pagination.Page {
			return volumes.VolumePage{LinkedPageBase: pagination.LinkedPageBase{PageResult: r}}
		})
	} else {
		list = volumes.List(client, nil)
	}

	var resources []terraformutils.Resource
	err := list.EachPage(context.Background(), func(_ context.Context, page pagination.Page) (bool, error) {
		var items []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		}
		if err := volumes.ExtractVolumesInto(page, &items); err != nil {
			return false, err
		}
		for _, v := range items {
			if v.ID == "" {
				return false, fmt.Errorf("openstack: %s response missing volume ID", g.volumeType)
			}
			name := v.Name
			if g.volumeType == volumeV1 {
				name = v.DisplayName
			}
			if name == "" {
				name = v.ID
			}
			resources = append(resources, terraformutils.NewSimpleResource(v.ID, name, g.volumeType, "openstack", nil))
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}

func (g *BlockStorageGenerator) ConfigureImportProvider(wrapper *providerwrapper.ProviderWrapper) error {
	return g.checkVolumeSchema(wrapper.GetSchema())
}

func (g *BlockStorageGenerator) checkVolumeSchema(schema *providerproto.GetProviderSchemaResponse) error {
	if err := schema.Diagnostics.Err(); err != nil {
		return err
	}
	if schema.ResourceTypes[g.volumeType].Block == nil {
		return fmt.Errorf("openstack: installed provider has no managed %s schema; use a Cinder v3 endpoint or initialize terraform-provider-openstack/openstack 1.54.1 for legacy volumes", g.volumeType)
	}
	return nil
}

// Generate TerraformResources from OpenStack API,
func (g *BlockStorageGenerator) InitResources() error {
	opts, err := openstack.AuthOptionsFromEnv()
	if err != nil {
		return err
	}

	provider, err := openstack.AuthenticatedClient(context.Background(), opts)
	if err != nil {
		return err
	}

	eo := gophercloud.EndpointOpts{
		Region: g.GetArgs()["region"].(string),
	}

	return g.loadVolumes(provider, eo)
}
