// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"strconv"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type VpcGenerator struct {
	TencentCloudService
}

func (g *VpcGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := vpc.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	vpcs := g.Selection(terraformutils.Kind{Name: "vpc"})
	if !vpcs.Reads() {
		return nil
	}
	request := vpc.NewDescribeVpcsRequest()
	if ids, all := vpcs.IDs(); !all {
		request.VpcIds = common.StringPtrs(ids)
	}

	offset := 0
	pageSize := 50
	allVpcs := make([]*vpc.Vpc, 0)

	for {
		offsetString := strconv.Itoa(offset)
		limitString := strconv.Itoa(pageSize)
		request.Offset = &offsetString
		request.Limit = &limitString
		response, err := client.DescribeVpcs(request)
		if err != nil {
			return err
		}

		allVpcs = append(allVpcs, response.Response.VpcSet...)
		if len(response.Response.VpcSet) < pageSize {
			break
		}
		offset += pageSize
	}

	for _, vpcInstance := range allVpcs {
		resource := terraformutils.NewResource(
			*vpcInstance.VpcId,
			*vpcInstance.VpcName+"_"+*vpcInstance.VpcId,
			"tencentcloud_vpc",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(vpcs, resource)
	}

	return nil
}
