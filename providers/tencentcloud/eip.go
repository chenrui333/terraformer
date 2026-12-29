// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type EipGenerator struct {
	TencentCloudService
}

func (g *EipGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := vpc.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	addresses := g.Selection(terraformutils.Kind{Name: "eip", Below: []terraformutils.Kind{
		{Name: "eip_association", Under: terraformutils.IDsStartWithParent("::")},
	}})
	if !addresses.Reads() {
		return nil
	}
	var offset int64
	var pageSize int64 = 50
	allInstances := make([]*vpc.Address, 0)
	request := vpc.NewDescribeAddressesRequest()
	if ids, all := addresses.IDs(); !all {
		request.AddressIds = common.StringPtrs(ids)
	}

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeAddresses(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.AddressSet...)
		if len(response.Response.AddressSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.AddressId,
			*instance.AddressId,
			"tencentcloud_eip",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(addresses, resource)

		if instance.InstanceId != nil && *instance.InstanceId != "" {
			association := terraformutils.NewResource(
				*instance.AddressId+"::"+*instance.InstanceId,
				*instance.AddressId,
				"tencentcloud_eip_association",
				"tencentcloud",
				map[string]string{},
				[]string{},
				map[string]interface{}{},
			)
			association.AdditionalFields["eip_id"] = "${tencentcloud_eip." + resource.ResourceName + ".id}"
			g.Emit(addresses.Below("eip_association", *instance.AddressId), association)
		}
	}

	return nil
}
