// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	clb "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/clb/v20180317"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

type ClbGenerator struct {
	TencentCloudService
}

// The ID of an attachment has the parts in the opposite order: rule, listener,
// load balancer. The rule is empty for a listener.
func attachmentUnder(id string, path []string) bool {
	parts := strings.Split(path[len(path)-1], "#")
	slices.Reverse(parts)
	parent := strings.Join(parts, "#")
	return id == parent || strings.HasSuffix(id, "#"+parent)
}

var balancerKinds = terraformutils.Kind{Name: "clb_instance", Below: []terraformutils.Kind{
	{Name: "clb_listener", Under: terraformutils.IDsStartWithParent("#"), Below: []terraformutils.Kind{
		{Name: "clb_attachment", Under: attachmentUnder},
		{Name: "clb_listener_rule", Under: terraformutils.IDsStartWithParent("#"), Below: []terraformutils.Kind{
			{Name: "clb_attachment", Under: attachmentUnder},
		}},
	}},
}}

func (g *ClbGenerator) InitResources() error {
	args := g.GetArgs()
	region := args["region"].(string)
	credential := args["credential"].(common.Credential)
	profile := NewTencentCloudClientProfile()
	client, err := clb.NewClient(&credential, region, profile)
	if err != nil {
		return err
	}

	balancers := g.Selection(balancerKinds)
	if !balancers.Reads() {
		return nil
	}
	request := clb.NewDescribeLoadBalancersRequest()
	if ids, all := balancers.IDs(); !all {
		request.LoadBalancerIds = common.StringPtrs(ids)
	}

	var offset int64
	var pageSize int64 = 50
	allInstances := make([]*clb.LoadBalancer, 0)

	for {
		request.Offset = &offset
		request.Limit = &pageSize
		response, err := client.DescribeLoadBalancers(request)
		if err != nil {
			return err
		}

		allInstances = append(allInstances, response.Response.LoadBalancerSet...)
		if len(response.Response.LoadBalancerSet) < int(pageSize) {
			break
		}
		offset += pageSize
	}

	for _, instance := range allInstances {
		resource := terraformutils.NewResource(
			*instance.LoadBalancerId,
			*instance.LoadBalancerName+"_"+*instance.LoadBalancerId,
			"tencentcloud_clb_instance",
			"tencentcloud",
			map[string]string{},
			[]string{},
			map[string]interface{}{},
		)
		g.Emit(balancers, resource)

		if !balancers.Visits(*instance.LoadBalancerId) {
			continue
		}
		if err := g.loadListener(client, balancers.Below("clb_listener", *instance.LoadBalancerId), *instance.LoadBalancerId, resource.ResourceName); err != nil {
			return err
		}
	}

	return nil
}

func (g *ClbGenerator) loadListener(client *clb.Client, listeners terraformutils.Selection, loadBalancerID, resourceName string) error {
	request := clb.NewDescribeTargetsRequest()
	request.LoadBalancerId = &loadBalancerID
	response, err := client.DescribeTargets(request)
	if err != nil {
		return err
	}

	for _, listener := range response.Response.Listeners {
		resource := terraformutils.NewResource(
			loadBalancerID+"#"+*listener.ListenerId,
			*listener.ListenerId,
			"tencentcloud_clb_listener",
			"tencentcloud",
			map[string]string{
				"scheduler": "WRR",
			},
			[]string{},
			map[string]interface{}{},
		)
		resource.AdditionalFields["clb_id"] = "${tencentcloud_clb_instance." + resourceName + ".id}"
		g.Emit(listeners, resource)
		attachments := listeners.Below("clb_attachment", resource.InstanceState.ID)
		rules := listeners.Below("clb_listener_rule", resource.InstanceState.ID)
		if len(listener.Targets) > 0 {
			attachmentResource := terraformutils.NewResource(
				"#"+*listener.ListenerId+"#"+loadBalancerID,
				*listener.ListenerId,
				"tencentcloud_clb_attachment",
				"tencentcloud",
				map[string]string{},
				[]string{},
				map[string]interface{}{},
			)
			attachmentResource.AdditionalFields["clb_id"] = "${tencentcloud_clb_instance." + resourceName + ".id}"
			attachmentResource.AdditionalFields["listener_id"] = "${tencentcloud_clb_listener." + resource.ResourceName + ".listener_id}"
			g.Emit(attachments, attachmentResource)
		}

		for _, rule := range listener.Rules {
			ruleResource := terraformutils.NewResource(
				loadBalancerID+"#"+*listener.ListenerId+"#"+*rule.LocationId,
				*rule.LocationId,
				"tencentcloud_clb_listener_rule",
				"tencentcloud",
				map[string]string{},
				[]string{},
				map[string]interface{}{},
			)
			ruleResource.AdditionalFields["clb_id"] = "${tencentcloud_clb_instance." + resourceName + ".id}"
			ruleResource.AdditionalFields["listener_id"] = "${tencentcloud_clb_listener." + resource.ResourceName + ".listener_id}"
			g.Emit(rules, ruleResource)

			if len(rule.Targets) > 0 {
				attachmentResource := terraformutils.NewResource(
					*rule.LocationId+"#"+*listener.ListenerId+"#"+loadBalancerID,
					*rule.LocationId,
					"tencentcloud_clb_attachment",
					"tencentcloud",
					map[string]string{},
					[]string{},
					map[string]interface{}{},
				)
				attachmentResource.AdditionalFields["clb_id"] = "${tencentcloud_clb_instance." + resourceName + ".id}"
				attachmentResource.AdditionalFields["listener_id"] = "${tencentcloud_clb_listener." + resource.ResourceName + ".listener_id}"
				attachmentResource.AdditionalFields["rule_id"] = "${tencentcloud_clb_listener_rule." + ruleResource.ResourceName + ".rule_id}"
				g.Emit(rules.Below("clb_attachment", ruleResource.InstanceState.ID), attachmentResource)
			}
		}
	}

	return nil
}

func (g *ClbGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		if resource.InstanceInfo.Type == "tencentcloud_clb_listener" ||
			resource.InstanceInfo.Type == "tencentcloud_clb_listener_rule" {
			if v, ok := resource.Item["session_expire_time"]; ok {
				sessionExpireTime := v.(string)
				if sessionExpireTime == "0" {
					delete(resource.Item, "session_expire_time")
				}
			}
			if _, ok := resource.Item["sni_switch"]; ok {
				if v, ok := resource.Item["protocol"]; ok && v.(string) != "HTTPS" {
					delete(resource.Item, "sni_switch")
				}
			}
		}
	}
	return nil
}
