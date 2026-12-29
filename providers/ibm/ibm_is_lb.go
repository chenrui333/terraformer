// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"strings"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// LBGenerator ...
type LBGenerator struct {
	IBMService
}

func (g LBGenerator) createLBResources(lbID, lbName string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		lbID,
		normalizeResourceName(lbName, false),
		"ibm_is_lb",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})

	// Deprecated parameters
	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^profile$",
	)
	return resource
}

func (g LBGenerator) createLBPoolResources(lbID, lbPoolID, lbPoolName string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", lbID, lbPoolID),
		normalizeResourceName(lbPoolName, false),
		"ibm_is_lb_pool",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})
	return resources
}

func (g LBGenerator) createLBPoolMemberResources(lbID, lbPoolID, lbPoolMemberID, lbPoolMemberName string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s/%s", lbID, lbPoolID, lbPoolMemberID),
		normalizeResourceName(lbPoolMemberName, false),
		"ibm_is_lb_pool_member",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})
	return resources
}

func (g LBGenerator) createLBListenerResources(lbID, lbListenerID, lbListenerName string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", lbID, lbListenerID),
		normalizeResourceName(lbListenerName, false),
		"ibm_is_lb_listener",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})
	return resources
}

func (g LBGenerator) createLBListenerPolicyResources(lbID, lbListenerID, lbListenerPolicyID, lbListenerPolicyName string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s/%s", lbID, lbListenerID, lbListenerPolicyID),
		normalizeResourceName(lbListenerPolicyName, false),
		"ibm_is_lb_listener_policy",
		"ibm",
		map[string]string{
			"target_http_status_code": "302",
		},
		[]string{},
		map[string]interface{}{})
	return resources
}

func (g LBGenerator) createLBListenerPolicyRuleResources(lbID, lbListenerID, lbListenerPolicyID, lbListenerPolicyRuleID, lbListenerPolicyName string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s/%s/%s", lbID, lbListenerID, lbListenerPolicyID, lbListenerPolicyRuleID),
		normalizeResourceName(lbListenerPolicyName, false),
		"ibm_is_lb_listener_policy_rule",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})
	return resources
}

// Every ID repeats the ID of the parent.
var underParent = terraformutils.IDsStartWithParent("/")

var lbKinds = terraformutils.Kind{Name: "is_lb", Below: []terraformutils.Kind{
	{Name: "is_lb_pool", Under: underParent, Below: []terraformutils.Kind{{Name: "is_lb_pool_member", Under: underParent}}},
	{Name: "is_lb_listener", Under: underParent, Below: []terraformutils.Kind{
		{Name: "is_lb_listener_policy", Under: underParent, Below: []terraformutils.Kind{{Name: "is_lb_listener_policy_rule", Under: underParent}}},
	}},
}}

// InitResources ...
func (g *LBGenerator) InitResources() error {
	region := g.Args["region"].(string)
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("no API key set")
	}

	rg := g.Args["resource_group"]
	if rg != nil {
		_ = rg.(string)
	}

	isURL := GetVPCEndPoint(region)
	iamURL := GetAuthEndPoint()
	vpcoptions := &vpcv1.VpcV1Options{
		URL: isURL,
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    iamURL,
		},
	}
	vpcclient, err := vpcv1.NewVpcV1(vpcoptions)
	if err != nil {
		return err
	}
	lbs, err := cursorPages(func(start *string) (page[vpcv1.LoadBalancer], error) {
		list, _, err := vpcclient.ListLoadBalancers(&vpcv1.ListLoadBalancersOptions{Start: start})
		if err != nil || list == nil {
			return page[vpcv1.LoadBalancer]{}, pageError(err)
		}
		return vpcPage(list.LoadBalancers, list.Next, list.TotalCount)
	}, func(item *vpcv1.LoadBalancer) *string { return item.ID })
	if err != nil {
		return fmt.Errorf("error fetching load balancers: %w", err)
	}
	balancers := g.Selection(lbKinds)
	for _, lb := range lbs {
		g.Emit(balancers, g.createLBResources(*lb.ID, *lb.Name))
		if err := g.loadLBPools(vpcclient, balancers.Below("is_lb_pool", *lb.ID), lb.ID); err != nil {
			return err
		}
		if err := g.loadLBListeners(vpcclient, balancers.Below("is_lb_listener", *lb.ID), lb.ID); err != nil {
			return err
		}
	}
	return g.finishInventory()
}

func (g *LBGenerator) loadLBPools(client *vpcv1.VpcV1, pools terraformutils.Selection, lbID *string) error {
	if !pools.Reads() {
		return nil
	}
	list, response, err := client.ListLoadBalancerPools(&vpcv1.ListLoadBalancerPoolsOptions{LoadBalancerID: lbID})
	if err != nil {
		return fmt.Errorf("error fetching Load Balancer Pools %w\n%s", err, response)
	}
	for _, pool := range list.Pools {
		resource := g.createLBPoolResources(*lbID, *pool.ID, *pool.Name)
		g.Emit(pools, resource)
		if !pools.Visits(resource.InstanceState.ID) {
			continue
		}
		members := pools.Below("is_lb_pool_member", resource.InstanceState.ID)
		list, response, err := client.ListLoadBalancerPoolMembers(&vpcv1.ListLoadBalancerPoolMembersOptions{LoadBalancerID: lbID, PoolID: pool.ID})
		if err != nil {
			return fmt.Errorf("error fetching Load Balancer Pool Members %w\n%s", err, response)
		}
		for _, member := range list.Members {
			g.Emit(members, g.createLBPoolMemberResources(*lbID, *pool.ID, *member.ID, *pool.Name))
		}
	}
	return nil
}

func (g *LBGenerator) loadLBListeners(client *vpcv1.VpcV1, listeners terraformutils.Selection, lbID *string) error {
	if !listeners.Reads() {
		return nil
	}
	list, response, err := client.ListLoadBalancerListeners(&vpcv1.ListLoadBalancerListenersOptions{LoadBalancerID: lbID})
	if err != nil {
		return fmt.Errorf("error fetching Load Balancer Listeners %w\n%s", err, response)
	}
	for _, listener := range list.Listeners {
		resource := g.createLBListenerResources(*lbID, *listener.ID, *listener.ID)
		g.Emit(listeners, resource)
		if err := g.loadLBListenerPolicies(client, listeners.Below("is_lb_listener_policy", resource.InstanceState.ID), lbID, listener.ID); err != nil {
			return err
		}
	}
	return nil
}

func (g *LBGenerator) loadLBListenerPolicies(client *vpcv1.VpcV1, policies terraformutils.Selection, lbID, listenerID *string) error {
	if !policies.Reads() {
		return nil
	}
	list, response, err := client.ListLoadBalancerListenerPolicies(&vpcv1.ListLoadBalancerListenerPoliciesOptions{LoadBalancerID: lbID, ListenerID: listenerID})
	if err != nil {
		return fmt.Errorf("error fetching Load Balancer Listener Policies %w\n%s", err, response)
	}
	for _, policy := range list.Policies {
		resource := g.createLBListenerPolicyResources(*lbID, *listenerID, *policy.ID, *policy.Name)
		g.Emit(policies, resource)
		if !policies.Visits(resource.InstanceState.ID) {
			continue
		}
		rules := policies.Below("is_lb_listener_policy_rule", resource.InstanceState.ID)
		list, response, err := client.ListLoadBalancerListenerPolicyRules(&vpcv1.ListLoadBalancerListenerPolicyRulesOptions{LoadBalancerID: lbID, ListenerID: listenerID, PolicyID: policy.ID})
		if err != nil {
			return fmt.Errorf("error fetching Load Balancer Listener Policy Rules %w\n%s", err, response)
		}
		for _, rule := range list.Rules {
			g.Emit(rules, g.createLBListenerPolicyRuleResources(*lbID, *listenerID, *policy.ID, *rule.ID, *rule.ID))
		}
	}
	return nil
}

func (g *LBGenerator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "ibm_is_lb" {
			continue
		}

		for i, pool := range g.Resources {
			if pool.InstanceInfo.Type != "ibm_is_lb_pool" {
				continue
			}
			if pool.InstanceState.Attributes["lb"] == r.InstanceState.Attributes["id"] {
				g.Resources[i].Item["lb"] = "${ibm_is_lb." + r.ResourceName + ".id}"
			}
			for i, poolMember := range g.Resources {
				if poolMember.InstanceInfo.Type != "ibm_is_lb_pool_member" {
					continue
				}

				poolID := strings.Split(pool.InstanceState.Attributes["id"], "/")[1]
				if poolMember.InstanceState.Attributes["pool"] == poolID {
					g.Resources[i].Item["pool"] = "${ibm_is_lb_pool." + pool.ResourceName + ".id}"
				}
			}
		}

		for i, poolMember := range g.Resources {
			if poolMember.InstanceInfo.Type != "ibm_is_lb_pool_member" {
				continue
			}
			if poolMember.InstanceState.Attributes["lb"] == r.InstanceState.Attributes["id"] {
				g.Resources[i].Item["lb"] = "${ibm_is_lb." + r.ResourceName + ".id}"
			}
		}

		for i, listener := range g.Resources {
			if listener.InstanceInfo.Type != "ibm_is_lb_listener" {
				continue
			}
			if listener.InstanceState.Attributes["lb"] == r.InstanceState.Attributes["id"] {
				g.Resources[i].Item["lb"] = "${ibm_is_lb." + r.ResourceName + ".id}"
			}
		}

		for i, listenerPolicy := range g.Resources {
			if listenerPolicy.InstanceInfo.Type != "ibm_is_lb_listener_policy" {
				continue
			}
			if listenerPolicy.InstanceState.Attributes["lb"] == r.InstanceState.Attributes["id"] {
				g.Resources[i].Item["lb"] = "${ibm_is_lb." + r.ResourceName + ".id}"
			}
			for i, listenerPolicyRule := range g.Resources {
				if listenerPolicyRule.InstanceInfo.Type != "ibm_is_lb_listener_policy_rule" {
					continue
				}

				if listenerPolicyRule.InstanceState.Attributes["listener"] == listenerPolicy.InstanceState.Attributes["id"] {
					g.Resources[i].Item["listener"] = "${ibm_is_lb_listener_policy." + listenerPolicy.ResourceName + ".id}"
				}
			}
		}

		for i, listenerPolicyRule := range g.Resources {
			if listenerPolicyRule.InstanceInfo.Type != "ibm_is_lb_listener_policy_rule" {
				continue
			}
			if listenerPolicyRule.InstanceState.Attributes["lb"] == r.InstanceState.Attributes["id"] {
				g.Resources[i].Item["lb"] = "${ibm_is_lb." + r.ResourceName + ".id}"
			}
		}
	}

	return nil
}
