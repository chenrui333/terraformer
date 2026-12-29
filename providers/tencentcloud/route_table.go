// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type RouteTableGenerator struct {
	TencentCloudService
}

func (g *RouteTableGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := vpc.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	tables := g.Selection(terraformutils.Kind{Name: "route_table", Below: []terraformutils.Kind{
		{Name: "route_table_entry", Under: func(id string, path []string) bool { return strings.HasSuffix(id, "."+path[len(path)-1]) }},
	}})
	if !tables.Reads() {
		return nil
	}
	request := vpc.NewDescribeRouteTablesRequest()

	if ids, all := tables.IDs(); !all {
		request.RouteTableIds = common.StringPtrs(ids)
	}

	offset := 0
	pageSize := 50
	allInstances := make([]*vpc.RouteTable, 0)

	for {
		offsetString := strconv.Itoa(offset)
		limitString := strconv.Itoa(pageSize)
		request.Offset = &offsetString
		request.Limit = &limitString
		response, err := client.DescribeRouteTables(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.RouteTableSet...)
		if len(response.Response.RouteTableSet) < pageSize {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.RouteTableId,
			*instance.RouteTableName+"_"+*instance.RouteTableId,
			"tencentcloud_route_table",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(tables, resource)
		entries := tables.Below("route_table_entry", *instance.RouteTableId)

		for _, entry := range instance.RouteSet {
			entryID := fmt.Sprintf("%d.%s", *entry.RouteId, *instance.RouteTableId)
			entryName := fmt.Sprintf("%s_%d", *instance.RouteTableId, *entry.RouteId)
			entryResource := terraformutils.NewResource(
				entryID,
				entryName,
				"tencentcloud_route_table_entry",
				"tencentcloud",
				map[string]string{},
				[]string{},
				map[string]interface{}{},
			)
			// Route table id could be connected
			g.Emit(entries, entryResource)
		}
	}

	return nil
}
