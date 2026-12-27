// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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

// Tencent Cloud masks origin keys, for example as "cc****cc". A later change of
// the same block would store the mask as the key.
const cdnKeyReason = "its origin or signature keys are masked, or would be written to configuration and state"

func (g *CdnGenerator) PostConvertHook() error {
	var keys []string
	for _, origin := range []string{"aws", "hw", "oss", "others", "qn"} {
		keys = append(keys, origin+"_private_access.access_key", origin+"_private_access.secret_key")
	}
	for _, signature := range []string{"type_a", "type_b", "type_c", "type_d"} {
		keys = append(keys, "authentication."+signature+".secret_key", "authentication."+signature+".backup_secret_key")
	}
	if err := g.SkipRefreshed(importreport.ReasonCredential, "tencentcloud_cdn_domain", cdnKeyReason, terraformutils.HoldsAny(keys...)); err != nil {
		return err
	}
	for _, resource := range g.Resources {
		if resource.InstanceInfo.Type == "tencentcloud_cdn_domain" {
			httpsConfigs := resource.Item["https_config"].([]interface{})
			if len(httpsConfigs) > 0 {
				config := httpsConfigs[0].(map[string]interface{})
				if config["https_switch"] == "on" &&
					resource.InstanceState.Attributes["https_config.0.server_certificate_config.#"] == "1" {
					serverCert := map[string]interface{}{
						"certificate_content": "",
						"private_key":         "",
					}
					serverCerts := make([]interface{}, 0, 1)
					serverCerts = append(serverCerts, serverCert)
					config["server_certificate_config"] = serverCerts
				}
				if config["verify_client"] == "on" {
					clientCert := map[string]interface{}{
						"certificate_content": "",
					}
					clientCerts := make([]interface{}, 0, 1)
					clientCerts = append(clientCerts, clientCert)
					config["client_certificate_config"] = clientCerts
				}
				httpsConfigs[0] = config
			}
			resource.Item["https_config"] = httpsConfigs
		}
	}
	return nil
}
