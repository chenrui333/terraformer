// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"github.com/chenrui333/terraformer/terraformutils"
	cdb "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cdb/v20170320"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

type MysqlGenerator struct {
	TencentCloudService
}

func (g *MysqlGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := cdb.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	request := cdb.NewDescribeDBInstancesRequest()
	// One list has both types, so both need an ID to ask for less.
	primaries, replicas := g.SelectedIDs("mysql_instance"), g.SelectedIDs("mysql_readonly_instance")
	if len(primaries) != 0 && len(replicas) != 0 {
		request.InstanceIds = common.StringPtrs(append(primaries, replicas...))
	}

	var offset uint64
	var pageSize uint64 = 50
	allInstances := make([]*cdb.InstanceInfo, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeDBInstances(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.Items...)
		if len(response.Response.Items) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		switch *instance.InstanceType {
		case 1:
			resource := terraformutils.NewResource(
				*instance.InstanceId,
				*instance.InstanceName+"_"+*instance.InstanceId,
				"tencentcloud_mysql_instance",
				"tencentcloud",
				map[string]string{
					"force_delete":   "false",
					"prepaid_period": "1",
				},
				[]string{},
				map[string]interface{}{},
			)
			g.Resources = append(g.Resources, resource)
		case 3:
			resource := terraformutils.NewResource(
				*instance.InstanceId,
				*instance.InstanceName+"_"+*instance.InstanceId,
				"tencentcloud_mysql_readonly_instance",
				"tencentcloud",
				map[string]string{
					"force_delete":   "false",
					"prepaid_period": "1",
				},
				[]string{},
				map[string]interface{}{},
			)
			g.Resources = append(g.Resources, resource)
		}
	}

	return nil
}

func (g *MysqlGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		delete(resource.Item, "pay_type")
		delete(resource.Item, "period")
		if resource.InstanceInfo.Type != "tencentcloud_mysql_readonly_instance" {
			continue
		}
		if masterID, exist := resource.InstanceState.Attributes["master_instance_id"]; exist {
			for _, r := range g.Resources {
				if r.InstanceInfo.Type != "tencentcloud_mysql_instance" {
					continue
				}
				if masterID == r.InstanceState.Attributes["id"] {
					resource.Item["master_instance_id"] = "${tencentcloud_mysql_instance." + r.ResourceName + ".id}"
				}
			}
		}
	}
	return nil
}
