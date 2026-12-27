// SPDX-License-Identifier: Apache-2.0

package openstack

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/pagination"
)

type ComputeGenerator struct {
	OpenStackService
}

const volumeAttachment = "openstack_compute_volume_attach_v2"

// attachedDevice returns the device of a volume on one server. Several servers
// can share a volume.
func attachedDevice(volume volumes.Volume, serverID string) string {
	for _, attachment := range volume.Attachments {
		if attachment.ServerID == serverID {
			return attachment.Device
		}
	}
	return ""
}

// createResources iterate on all openstack_compute_instance_v2
func (g *ComputeGenerator) createResources(list *pagination.Pager, volclient *gophercloud.ServiceClient) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}

	err := list.EachPage(context.Background(), func(ctx context.Context, page pagination.Page) (bool, error) {
		servers, err := servers.ExtractServers(page)
		if err != nil {
			return false, err
		}

		for _, s := range servers {
			var bds = []map[string]interface{}{}
			var vol []volumes.Volume
			t := map[string]interface{}{}
			if volclient == nil {
				g.CountObjects(importreport.ReasonUnsupported, volumeAttachment, len(s.AttachedVolumes))
			} else {
				for _, av := range s.AttachedVolumes {
					onevol, err := volumes.Get(ctx, volclient, av.ID).Extract()
					if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
						if err := g.SkipResource(importreport.ReasonPermission, volumeAttachment, s.ID+"/"+av.ID, "Cinder does not show its volume to this project"); err != nil {
							return false, err
						}
						continue
					}
					if err != nil {
						return false, fmt.Errorf("get attached volume %s of server %s: %w", av.ID, s.ID, err)
					}
					vol = append(vol, *onevol)
				}

				sort.SliceStable(vol, func(i, j int) bool {
					return attachedDevice(vol[i], s.ID) < attachedDevice(vol[j], s.ID)
				})

				var bindex = 0
				var dependsOn = ""
				for _, v := range vol {
					if v.Bootable == "true" && v.VolumeImageMetadata != nil {
						bds = append(bds, map[string]interface{}{
							"source_type":           "image",
							"uuid":                  v.VolumeImageMetadata["image_id"],
							"volume_size":           strconv.Itoa(v.Size),
							"boot_index":            strconv.Itoa(bindex),
							"destination_type":      "volume",
							"delete_on_termination": "false",
						})
						bindex++
					} else {
						tv := map[string]interface{}{}
						if dependsOn != "" {
							tv["depends_on"] = []string{dependsOn}
						}

						name := s.Name + strings.ReplaceAll(attachedDevice(v, s.ID), "/dev/", "")
						rid := s.ID + "/" + v.ID
						resource := terraformutils.NewResource(
							rid,
							name,
							volumeAttachment,
							"openstack",
							map[string]string{},
							[]string{},
							tv,
						)
						dependsOn = volumeAttachment + "." + terraformutils.TfSanitize(name)
						tv["instance_name"] = terraformutils.TfSanitize(s.Name)
						if v.Name == "" {
							v.Name = v.ID
						}
						tv["volume_name"] = terraformutils.TfSanitize(v.Name)
						resources = append(resources, resource)
					}
				}
			}

			if len(bds) > 0 {
				t = map[string]interface{}{"block_device": bds}
			}

			resource := terraformutils.NewResource(
				s.ID,
				s.Name,
				"openstack_compute_instance_v2",
				"openstack",
				map[string]string{},
				[]string{},
				t,
			)

			resources = append(resources, resource)
		}

		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return resources, nil
}

// Generate TerraformResources from OpenStack API,
func (g *ComputeGenerator) InitResources() error {
	opts, err := openstack.AuthOptionsFromEnv()
	if err != nil {
		return err
	}

	provider, err := openstack.AuthenticatedClient(context.Background(), opts)
	if err != nil {
		return err
	}

	return g.loadServers(provider, gophercloud.EndpointOpts{Region: g.GetArgs()["region"].(string)})
}

func (g *ComputeGenerator) loadServers(provider *gophercloud.ProviderClient, eo gophercloud.EndpointOpts) error {
	client, err := openstack.NewComputeV2(provider, eo)
	if err != nil {
		return err
	}

	list := servers.List(client, nil)
	volclient, err := openstack.NewBlockStorageV3(provider, eo)
	if _, missing := errors.AsType[*gophercloud.ErrEndpointNotFound](err); missing {
		log.Println("VolumeImageMetadata requires blockStorage API v3")
		volclient = nil
	} else if err != nil {
		return fmt.Errorf("discover Cinder v3 endpoint: %w", err)
	}
	resources, err := g.createResources(&list, volclient)
	if err != nil {
		return err
	}
	g.Resources = resources

	return nil
}

func (g *ComputeGenerator) PostConvertHook() error {
	for i, r := range g.Resources {
		if r.InstanceInfo.Type == volumeAttachment {
			g.Resources[i].Item["volume_id"] = "${openstack_blockstorage_volume_v3." + r.AdditionalFields["volume_name"].(string) + ".id}"
			g.Resources[i].Item["instance_id"] = "${openstack_compute_instance_v2." + r.AdditionalFields["instance_name"].(string) + ".id}"
			delete(g.Resources[i].Item, "volume_name")
			delete(g.Resources[i].Item, "instance_name")
			delete(g.Resources[i].Item, "device")
		}
		if r.InstanceInfo.Type != "openstack_compute_instance_v2" {
			continue
		}

		// Copy "all_metadata.%" to "metadata.%"
		for k, v := range g.Resources[i].InstanceState.Attributes {
			if strings.HasPrefix(k, "all_metadata") {
				newKey := strings.Replace(k, "all_metadata", "metadata", 1)
				g.Resources[i].InstanceState.Attributes[newKey] = v
			}
		}
		// Replace "all_metadata" to "metadata"
		// because "all_metadata" field cannot be set as resource argument
		for k, v := range g.Resources[i].Item {
			if strings.HasPrefix(k, "all_metadata") {
				newKey := strings.Replace(k, "all_metadata", "metadata", 1)
				g.Resources[i].Item[newKey] = v
				delete(g.Resources[i].Item, k)
			}
		}
		if r.AdditionalFields["block_device"] != nil {
			bds := r.AdditionalFields["block_device"].([]map[string]interface{})
			for bi, bd := range bds {
				for k, v := range bd {
					g.Resources[i].InstanceState.Attributes["block_device."+strconv.Itoa(bi)+"."+k] = v.(string)
				}
			}

			g.Resources[i].InstanceState.Attributes["block_device.#"] = strconv.Itoa(len(bds))
		}
	}

	return nil
}
