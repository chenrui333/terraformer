// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	pts "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/pts/v20210728"
)

type PtsGenerator struct {
	TencentCloudService
}

func (g *PtsGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := pts.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	return g.DescribeProjects(client)
}
func (g *PtsGenerator) DescribeProjects(client *pts.Client) error {
	projects := g.Selection(terraformutils.Kind{Name: "pts_project"})
	if !projects.Reads() {
		return nil
	}
	request := pts.NewDescribeProjectsRequest()
	if ids, all := projects.IDs(); !all {
		request.ProjectIds = common.StringPtrs(ids)
	}

	var offset int64
	var limit int64 = 50
	allInstances := make([]*pts.Project, 0)
	for {
		request.Offset = &offset
		request.Limit = &limit
		response, err := client.DescribeProjects(request)
		if err != nil {
			return err
		}
		allInstances = append(allInstances, response.Response.ProjectSet...)
		if len(response.Response.ProjectSet) < int(limit) {
			break
		}

		offset += limit
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.ProjectId,
			*instance.ProjectId+"_"+*instance.ProjectId,
			"tencentcloud_pts_project",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(projects, resource)
	}

	return nil
}
