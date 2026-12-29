// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"os"
	"slices"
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
	for _, lb := range g.selectedLBs(lbs) {
		g.Resources = append(g.Resources, g.createLBResources(*lb.ID, *lb.Name))

		listLoadBalancerPoolsOptions := &vpcv1.ListLoadBalancerPoolsOptions{
			LoadBalancerID: lb.ID,
		}
		lbPools, response, err := vpcclient.ListLoadBalancerPools(listLoadBalancerPoolsOptions)
		if err != nil {
			return fmt.Errorf("error fetching Load Balancer Pools %w\n%s", err, response)
		}
		for _, lbPool := range lbPools.Pools {
			g.Resources = append(g.Resources, g.createLBPoolResources(*lb.ID, *lbPool.ID, *lbPool.Name))
			listLoadBalancerPoolMembersOptions := &vpcv1.ListLoadBalancerPoolMembersOptions{
				LoadBalancerID: lb.ID,
				PoolID:         lbPool.ID,
			}
			lbPoolMembers, response, err := vpcclient.ListLoadBalancerPoolMembers(listLoadBalancerPoolMembersOptions)
			if err != nil {
				return fmt.Errorf("error fetching Load Balancer Pool Members %w\n%s", err, response)
			}
			for _, lbPoolMember := range lbPoolMembers.Members {
				g.Resources = append(g.Resources, g.createLBPoolMemberResources(*lb.ID, *lbPool.ID, *lbPoolMember.ID, *lbPool.Name))
			}
		}

		listLoadBalancerListenersOptions := &vpcv1.ListLoadBalancerListenersOptions{
			LoadBalancerID: lb.ID,
		}
		lbListeners, response, err := vpcclient.ListLoadBalancerListeners(listLoadBalancerListenersOptions)
		if err != nil {
			return fmt.Errorf("error fetching Load Balancer Listeners %w\n%s", err, response)
		}
		for _, lbListener := range lbListeners.Listeners {
			g.Resources = append(g.Resources, g.createLBListenerResources(*lb.ID, *lbListener.ID, *lbListener.ID))
			listLoadBalancerListenerPoliciesOptions := &vpcv1.ListLoadBalancerListenerPoliciesOptions{
				LoadBalancerID: lb.ID,
				ListenerID:     lbListener.ID,
			}
			lbListenerPolicies, response, err := vpcclient.ListLoadBalancerListenerPolicies(listLoadBalancerListenerPoliciesOptions)
			if err != nil {
				return fmt.Errorf("error fetching Load Balancer Listener Policies %w\n%s", err, response)
			}
			for _, lbListenerPolicy := range lbListenerPolicies.Policies {
				g.Resources = append(g.Resources, g.createLBListenerPolicyResources(*lb.ID, *lbListener.ID, *lbListenerPolicy.ID, *lbListenerPolicy.Name))
				listLoadBalancerListenerPolicyRulesOptions := &vpcv1.ListLoadBalancerListenerPolicyRulesOptions{
					LoadBalancerID: lb.ID,
					ListenerID:     lbListener.ID,
					PolicyID:       lbListenerPolicy.ID,
				}
				lbListenerPolicyRules, response, err := vpcclient.ListLoadBalancerListenerPolicyRules(listLoadBalancerListenerPolicyRulesOptions)
				if err != nil {
					return fmt.Errorf("error fetching Load Balancer Listener Policy Rules %w\n%s", err, response)
				}
				for _, lbListenerPolicyRule := range lbListenerPolicyRules.Rules {
					g.Resources = append(g.Resources, g.createLBListenerPolicyRuleResources(*lb.ID, *lbListener.ID, *lbListenerPolicy.ID, *lbListenerPolicyRule.ID, *lbListenerPolicyRule.ID))
				}
			}
		}
	}
	return g.finishInventory()
}

// selectedLBs limits the reads below load balancers to those that can matter.
func (g *LBGenerator) selectedLBs(lbs []vpcv1.LoadBalancer) []vpcv1.LoadBalancer {
	ids := g.SelectedIDs("is_lb", "is_lb_listener", "is_lb_listener_policy", "is_lb_listener_policy_rule", "is_lb_pool", "is_lb_pool_member")
	if len(ids) == 0 {
		return lbs
	}
	return slices.DeleteFunc(lbs, func(lb vpcv1.LoadBalancer) bool { return !slices.Contains(ids, *lb.ID) })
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
