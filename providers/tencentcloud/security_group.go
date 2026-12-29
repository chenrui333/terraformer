// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type SecurityGroupGenerator struct {
	TencentCloudService
}

func (g *SecurityGroupGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := vpc.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	groups := g.Selection(terraformutils.Kind{Name: "security_group", Below: []terraformutils.Kind{
		{Name: "security_group_lite_rule", Under: sameID},
	}})
	if !groups.Reads() {
		return nil
	}
	request := vpc.NewDescribeSecurityGroupsRequest()
	if ids, all := groups.IDs(); !all {
		request.SecurityGroupIds = common.StringPtrs(ids)
	}

	var offset int64
	var pageSize int64 = 50
	allInstances := make([]*vpc.SecurityGroup, 0)

	for {
		offsetString := fmt.Sprintf("%d", offset)
		limitString := fmt.Sprintf("%d", pageSize)
		request.Offset = &offsetString
		request.Limit = &limitString
		response, err := client.DescribeSecurityGroups(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.SecurityGroupSet...)
		if len(response.Response.SecurityGroupSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.SecurityGroupId,
			*instance.SecurityGroupName+"_"+*instance.SecurityGroupId,
			"tencentcloud_security_group",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(groups, resource)

		ruleResource := terraformutils.NewResource(
			*instance.SecurityGroupId,
			*instance.SecurityGroupName+"_"+*instance.SecurityGroupId,
			"tencentcloud_security_group_lite_rule",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		ruleResource.AdditionalFields["security_group_id"] = "${tencentcloud_security_group." + resource.ResourceName + ".id}"
		g.Emit(groups.Below("security_group_lite_rule", *instance.SecurityGroupId), ruleResource)
	}

	return nil
}
