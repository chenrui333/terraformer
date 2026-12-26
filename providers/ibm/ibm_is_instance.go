// SPDX-License-Identifier: Apache-2.0

//nolint:staticcheck // lint triage: legacy provider/API/security baseline is tracked in #175.
package ibm

import (
	"fmt"
	"os"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// InstanceGenerator ...
type InstanceGenerator struct {
	IBMService
}

func (g InstanceGenerator) createInstanceResources(instanceID, instanceName, instanceImgID string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		instanceID,
		normalizeResourceName(instanceName, false),
		"ibm_is_instance",
		"ibm",
		map[string]string{
			"image": instanceImgID,
		},
		[]string{},
		map[string]interface{}{
			"keys": []string{},
		})

	// Data volumes are owned by the individual attachment resources.
	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^volumes$",
		"^port_speed$",
		"^primary_network_interface.[0-9].port_speed$",
		"^primary_network_interface.[0-9].primary_ip.[0-9].address$",
		"^primary_network_interface.[0-9].primary_ip.[0-9].reserved_ip$",
	)
	return resource
}

func (g *InstanceGenerator) addDataAttachments(instanceID string, attachments []vpcv1.VolumeAttachment) {
	for i := range attachments {
		a := &attachments[i]
		// Boot volumes belong to the instance; only attach existing data volumes.
		if *a.Type != vpcv1.VolumeAttachmentTypeDataConst || *a.Status != vpcv1.VolumeAttachmentStatusAttachedConst ||
			a.Volume == nil || a.Volume.ID == nil || a.Volume.Deleted != nil {
			continue
		}
		resource := terraformutils.NewResource(
			instanceID+"/"+*a.ID,
			instanceID+"_"+*a.ID,
			"ibm_is_instance_volume_attachment",
			"ibm",
			map[string]string{
				"instance":                           instanceID,
				"volume":                             *a.Volume.ID,
				"delete_volume_on_attachment_delete": "false",
			},
			[]string{},
			map[string]interface{}{})
		// Provider read also returns the mutually exclusive volume creation fields.
		resource.IgnoreKeys = append(resource.IgnoreKeys,
			"^(volume_name|iops|profile|capacity|snapshot|snapshot_crn|tags|bandwidth|encryption_key)$")
		g.Resources = append(g.Resources, resource)
	}
}

// InitResources ...
func (g *InstanceGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("No API key set")
	}

	isURL := GetVPCEndPoint(region)
	iamURL := GetAuthEndPoint()
	vpcoptions := &vpcv1.VpcV1Options{
		URL: isURL,
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    iamURL,
		},
	}
	vpcclient, err := vpcv1.NewVpcV1(vpcoptions)
	if err != nil {
		return err
	}
	rg, err := resourceGroupID(apiKey, g.Args["resource_group"].(string), region)
	if err != nil {
		return err
	}
	allrecs, err := listInstances(vpcclient, &vpcv1.ListInstancesOptions{ResourceGroupID: rg})
	if err != nil {
		return fmt.Errorf("error fetching Instances: %w", err)
	}

	for _, instance := range allrecs {
		var image string
		if instance.Image != nil && instance.Image.ID != nil {
			image = *instance.Image.ID
		}
		g.Resources = append(g.Resources, g.createInstanceResources(*instance.ID, *instance.Name, image))

		listVPCInsVolOptions := &vpcv1.ListInstanceVolumeAttachmentsOptions{
			InstanceID: instance.ID,
		}

		volumeAtts, response, err := vpcclient.ListInstanceVolumeAttachments(listVPCInsVolOptions)
		if err != nil {
			return fmt.Errorf("fetching vpc Instance volume Attachments %w\n%s", err, response)
		}
		g.addDataAttachments(*instance.ID, volumeAtts.VolumeAttachments)
	}
	return g.finishInventory()
}

func (g *InstanceGenerator) PostConvertHook() error {
	for i, r := range g.Resources {
		if r.InstanceInfo.Type != "ibm_is_instance_volume_attachment" {
			continue
		}
		for _, ri := range g.Resources {
			if ri.InstanceInfo.Type != "ibm_is_instance" {
				continue
			}
			if r.InstanceState.Attributes["instance"] == ri.InstanceState.Attributes["id"] {
				g.Resources[i].Item["instance"] = "${ibm_is_instance." + ri.ResourceName + ".id}"
			}
		}
	}

	return nil
}

func listInstances(client *vpcv1.VpcV1, options *vpcv1.ListInstancesOptions) ([]vpcv1.Instance, error) {
	return cursorPages(func(start *string) (page[vpcv1.Instance], error) {
		options.Start = start
		list, _, err := client.ListInstances(options)
		if err != nil || list == nil {
			return page[vpcv1.Instance]{}, pageError(err)
		}
		return vpcPage(list.Instances, list.Next, list.TotalCount)
	}, func(item *vpcv1.Instance) *string { return item.ID })
}
