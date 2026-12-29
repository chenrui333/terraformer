// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type ACLGenerator struct {
	TencentCloudService
}

func (g *ACLGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := vpc.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	acls := g.Selection(terraformutils.Kind{Name: "vpc_acl", Below: []terraformutils.Kind{
		{Name: "vpc_acl_attachment", Under: terraformutils.IDsStartWithParent("#")},
	}})
	if !acls.Reads() {
		return nil
	}
	request := vpc.NewDescribeNetworkAclsRequest()
	if ids, all := acls.IDs(); !all {
		request.NetworkAclIds = common.StringPtrs(ids)
	}

	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*vpc.NetworkAcl, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeNetworkAcls(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.NetworkAclSet...)
		if len(response.Response.NetworkAclSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.NetworkAclId,
			*instance.NetworkAclName+"_"+*instance.NetworkAclId,
			"tencentcloud_vpc_acl",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(acls, resource)
		attachments := acls.Below("vpc_acl_attachment", *instance.NetworkAclId)

		for _, subnet := range instance.SubnetSet {
			attachment := terraformutils.NewResource(
				*instance.NetworkAclId+"#"+*subnet.SubnetId,
				*instance.NetworkAclId+"_"+*subnet.SubnetId,
				"tencentcloud_vpc_acl_attachment",
				"tencentcloud",
				map[string]string{},
				[]string{},
				map[string]interface{}{},
			)
			attachment.AdditionalFields["acl_id"] = "${tencentcloud_vpc_acl." + resource.ResourceName + ".id}"
			g.Emit(attachments, attachment)
		}
	}

	return nil
}
