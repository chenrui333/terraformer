// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v9"
	"github.com/chenrui333/terraformer/terraformutils"
)

type LoadBalancerGenerator struct {
	AzureService
}

const loadBalancerShape = "Microsoft.Network/loadBalancers/*"

// ARM collection for each separately managed child of a load balancer.
var loadBalancerChildren = map[string]string{
	"lb_backend_address_pool": "backendAddressPools",
	"lb_nat_rule":             "inboundNatRules",
	"lb_outbound_rule":        "outboundRules",
	"lb_probe":                "probes",
	"lb_rule":                 "loadBalancingRules",
}

func (g *LoadBalancerGenerator) InitResources() error {
	ctx := context.Background()
	subscription, group, credential, options := g.getClientArgs()
	factory, err := armnetwork.NewClientFactory(subscription, credential, options)
	if err != nil {
		return err
	}
	client := factory.NewLoadBalancersClient()
	var balancers []*armnetwork.LoadBalancer
	if group != "" {
		balancers, err = collect(ctx, client.NewListPager(group, nil), func(r armnetwork.LoadBalancersClientListResponse) ([]*armnetwork.LoadBalancer, *string) {
			return r.Value, r.NextLink
		})
	} else {
		balancers, err = collect(ctx, client.NewListAllPager(nil), func(r armnetwork.LoadBalancersClientListAllResponse) ([]*armnetwork.LoadBalancer, *string) {
			return r.Value, r.NextLink
		})
	}
	if err != nil {
		return err
	}
	var managed map[string]bool
	if len(balancers) != 0 {
		if managed, err = g.managedGroups(); err != nil {
			return err
		}
	}
	family := []string{"lb"}
	for kind := range loadBalancerChildren {
		family = append(family, kind)
	}
	g.shapeFilters(loadBalancerShape, "lb")
	for kind, collection := range loadBalancerChildren {
		g.shapeFilters(loadBalancerShape+"/"+collection+"/*", kind)
	}
	for _, balancer := range balancers {
		id, err := armShape(*balancer.ID, loadBalancerShape)
		if err != nil {
			return err
		}
		scope, err := ParseAzureResourceID(id)
		if err != nil {
			return err
		}
		if g.skipManaged(managed, id, scope.ResourceGroup) {
			continue
		}
		if g.selectedType("lb", family...) {
			g.AppendSimpleResource(id, *balancer.Name, "azurerm_lb")
		}
		list := func(kind string, names func(group, balancer string) ([]string, error)) error {
			if !g.wantsChildren(id, family, kind) {
				return nil
			}
			children, err := names(scope.ResourceGroup, *balancer.Name)
			if err != nil {
				return err
			}
			for _, name := range children {
				// Reads of every child except a pool do not return its parent.
				g.Resources = append(g.Resources, terraformutils.NewResource(
					id+"/"+loadBalancerChildren[kind]+"/"+name, name, "azurerm_"+kind, g.ProviderName,
					map[string]string{"loadbalancer_id": id}, nil, nil))
			}
			return nil
		}
		if err := list("lb_probe", func(group, name string) ([]string, error) {
			probes, err := collect(ctx, factory.NewLoadBalancerProbesClient().NewListPager(group, name, nil), func(r armnetwork.LoadBalancerProbesClientListResponse) ([]*armnetwork.Probe, *string) {
				return r.Value, r.NextLink
			})
			return childNames(probes, func(p *armnetwork.Probe) *string { return p.Name }), err
		}); err != nil {
			return err
		}
		if err := list("lb_nat_rule", func(group, name string) ([]string, error) {
			rules, err := collect(ctx, factory.NewInboundNatRulesClient().NewListPager(group, name, nil), func(r armnetwork.InboundNatRulesClientListResponse) ([]*armnetwork.InboundNatRule, *string) {
				return r.Value, r.NextLink
			})
			return childNames(rules, userNatRule), err
		}); err != nil {
			return err
		}
		if err := list("lb_backend_address_pool", func(group, name string) ([]string, error) {
			pools, err := collect(ctx, factory.NewLoadBalancerBackendAddressPoolsClient().NewListPager(group, name, nil), func(r armnetwork.LoadBalancerBackendAddressPoolsClientListResponse) ([]*armnetwork.BackendAddressPool, *string) {
				return r.Value, r.NextLink
			})
			return childNames(pools, func(p *armnetwork.BackendAddressPool) *string { return p.Name }), err
		}); err != nil {
			return err
		}
		if err := list("lb_rule", func(group, name string) ([]string, error) {
			rules, err := collect(ctx, factory.NewLoadBalancerLoadBalancingRulesClient().NewListPager(group, name, nil), func(r armnetwork.LoadBalancerLoadBalancingRulesClientListResponse) ([]*armnetwork.LoadBalancingRule, *string) {
				return r.Value, r.NextLink
			})
			return childNames(rules, func(p *armnetwork.LoadBalancingRule) *string { return p.Name }), err
		}); err != nil {
			return err
		}
		if err := list("lb_outbound_rule", func(group, name string) ([]string, error) {
			rules, err := collect(ctx, factory.NewLoadBalancerOutboundRulesClient().NewListPager(group, name, nil), func(r armnetwork.LoadBalancerOutboundRulesClientListResponse) ([]*armnetwork.OutboundRule, *string) {
				return r.Value, r.NextLink
			})
			return childNames(rules, func(p *armnetwork.OutboundRule) *string { return p.Name }), err
		}); err != nil {
			return err
		}
	}
	return nil
}

func childNames[T any](items []*T, name func(*T) *string) []string {
	var names []string
	for _, item := range items {
		if n := name(item); n != nil {
			names = append(names, *n)
		}
	}
	return names
}

// A NAT pool creates one rule per scale set instance and replaces them as the
// scale set changes size.
func userNatRule(rule *armnetwork.InboundNatRule) *string {
	if p := rule.Properties; p != nil && p.BackendIPConfiguration != nil && p.BackendIPConfiguration.ID != nil &&
		strings.Contains(strings.ToLower(*p.BackendIPConfiguration.ID), "/virtualmachinescalesets/") {
		return nil
	}
	return rule.Name
}

// AzureRM reads an unset port or threshold as zero, then rejects zero. A rule
// has either a frontend port or a port range, and the other must be absent.
func (g *LoadBalancerGenerator) PostConvertHook() error {
	unset := map[string][]string{
		"azurerm_lb_nat_rule": {"frontend_port_start", "frontend_port_end"},
		"azurerm_lb_probe":    {"probe_threshold"},
	}
	for _, r := range g.Resources {
		keys := unset[r.InstanceInfo.Type]
		if pool := r.Item["backend_address_pool_id"]; r.InstanceInfo.Type == "azurerm_lb_nat_rule" && pool != nil && pool != "" {
			keys = []string{"frontend_port"}
		}
		for _, key := range keys {
			switch r.Item[key] {
			case "0", json.Number("0"):
				delete(r.Item, key)
			}
		}
	}
	return nil
}
