// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tat "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/tat/v20201028"
)

type TatGenerator struct {
	TencentCloudService
}

func (g *TatGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := tat.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	return g.DescribeCommands(client)
}
func (g *TatGenerator) DescribeCommands(client *tat.Client) error {
	commands := g.Selection(terraformutils.Kind{Name: "tat_command", Below: []terraformutils.Kind{{Name: "tat_invoker"}}})
	if !commands.Reads() {
		return nil
	}
	request := tat.NewDescribeCommandsRequest()
	if ids, all := commands.IDs(); !all {
		request.CommandIds = common.StringPtrs(ids)
	}

	var offset uint64
	var limit uint64 = 50
	allInstances := make([]*tat.Command, 0)
	for {
		request.Offset = &offset
		request.Limit = &limit
		response, err := client.DescribeCommands(request)
		if err != nil {
			return err
		}
		allInstances = append(allInstances, response.Response.CommandSet...)
		if len(response.Response.CommandSet) < int(limit) {
			break
		}

		offset += limit
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.CommandId,
			*instance.CommandId+"_"+*instance.CommandId,
			"tencentcloud_tat_command",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(commands, resource)
		if !commands.Visits(*instance.CommandId) {
			continue
		}
		invokers := commands.Below("tat_invoker", *instance.CommandId)
		if err := g.describeInvokers(client, invokers, *instance.CommandId, resource.ResourceName); err != nil {
			return err
		}
	}

	return nil
}
func (g *TatGenerator) describeInvokers(client *tat.Client, invokers terraformutils.Selection, commandID, resourceName string) error {
	request := tat.NewDescribeInvokersRequest()
	request.Filters = []*tat.Filter{
		{
			Name:   String("command-id"),
			Values: []*string{&commandID},
		},
	}
	var offset uint64
	var limit uint64 = 50
	allInstances := make([]*tat.Invoker, 0)
	for {
		request.Offset = &offset
		request.Limit = &limit
		response, err := client.DescribeInvokers(request)
		if err != nil {
			return err
		}
		allInstances = append(allInstances, response.Response.InvokerSet...)
		if len(response.Response.InvokerSet) < int(limit) {
			break
		}

		offset += limit
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.InvokerId,
			*instance.InvokerId+"_"+*instance.InvokerId,
			"tencentcloud_tat_invoker",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		resource.AdditionalFields["command_id"] = "${tencentcloud_tat_command." + resourceName + ".id}"
		g.Emit(invokers, resource)
	}

	return nil
}
