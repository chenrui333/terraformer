// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"github.com/chenrui333/terraformer/terraformutils"
	cbs "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cbs/v20170312"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

type CbsGenerator struct {
	TencentCloudService
}

// sameID is for a type that has the ID of its parent.
func sameID(id string, path []string) bool { return id == path[len(path)-1] }

func (g *CbsGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := cbs.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	disks := g.Selection(terraformutils.Kind{Name: "cbs_storage", Below: []terraformutils.Kind{
		{Name: "cbs_storage_attachment", Under: sameID},
	}})
	if !disks.Reads() {
		return nil
	}
	request := cbs.NewDescribeDisksRequest()

	if ids, all := disks.IDs(); !all {
		request.DiskIds = common.StringPtrs(ids)
	}

	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*cbs.Disk, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeDisks(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.DiskSet...)
		if len(response.Response.DiskSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.DiskId,
			*instance.DiskId,
			"tencentcloud_cbs_storage",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(disks, resource)

		if *instance.Attached {
			attachment := terraformutils.NewResource(
				*instance.DiskId,
				*instance.DiskId,
				"tencentcloud_cbs_storage_attachment",
				"tencentcloud",
				map[string]string{},
				[]string{},
				map[string]interface{}{},
			)
			attachment.AdditionalFields["storage_id"] = "${tencentcloud_cbs_storage." + resource.ResourceName + ".id}"
			g.Emit(disks.Below("cbs_storage_attachment", *instance.DiskId), attachment)
		}
	}

	return nil
}
