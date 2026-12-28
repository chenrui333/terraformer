// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"github.com/chenrui333/terraformer/terraformutils"
	cdn "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cdn/v20180606"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

type CdnGenerator struct {
	TencentCloudService
}

func (g *CdnGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := cdn.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	request := cdn.NewDescribeDomainsConfigRequest()

	var offset int64
	var pageSize int64 = 50
	allInstances := make([]*cdn.DetailDomain, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeDomainsConfig(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.Domains...)
		if len(response.Response.Domains) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.Domain,
			*instance.Domain,
			"tencentcloud_cdn_domain",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Resources = append(g.Resources, resource)
	}

	return nil
}
