// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/networkfirewall"
	"github.com/aws/aws-sdk-go-v2/service/networkfirewall/schemas"
	"github.com/aws/aws-sdk-go-v2/service/networkfirewall/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory(nfwFirewall, "network-firewall:ListFirewalls", readRoutingFirewall)
	registerInventory(nfwPolicy, "network-firewall:ListFirewallPolicies", readRoutingFirewall)
	registerInventory(nfwGroup, "network-firewall:ListRuleGroups", readRoutingFirewall)
}

func scopedFirewallARN(id, partition, region string) (arn.ARN, bool) {
	a, err := arn.Parse(id)
	return a, err == nil && a.Service == "network-firewall" && a.Partition == partition && a.Region == region
}

func readRoutingFirewall(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var flags sdkFlags
	client := (*networkfirewallSDKReader)(networkfirewall.NewFromConfig(cfg, func(o *networkfirewall.Options) { o.Protocol = flags.wrap(o.Protocol) }))
	partition := inventory.AWSPartition(cfg.Region)
	visit := func(id string) error {
		a, ok := scopedFirewallARN(id, partition, cfg.Region)
		if !ok {
			c.Status = inventory.Incomplete
			return nil
		}
		kind, name, _ := strings.Cut(a.Resource, "/")
		item := networkItem(c, account, id, a.AccountID, strings.HasPrefix(name, "FMManagedNetworkFirewall"), map[string]string{})
		if item == nil {
			return nil
		}
		if c.Type == nfwGroup {
			// Only list metadata. DescribeRuleGroup would retrieve rule bodies.
			item.Config["type"] = strings.TrimSuffix(kind, "-rulegroup")
			return nil
		}
		var err error
		if c.Type == nfwFirewall {
			err = routingFirewallDetails(ctx, client, &flags, c, item, a)
		} else {
			err = routingPolicyDetails(ctx, client, c, item, a)
		}
		if err != nil {
			// Detail denials do not establish absence or deny the list operation.
			c.Status = inventory.Incomplete
			networkActive(item, false)
			if awsDenied(err) && !awsCredentialRefreshFailed(err) {
				return nil
			}
		}
		return err
	}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case nfwFirewall:
			p, err := client.ListFirewalls(ctx, &networkfirewall.ListFirewallsInput{NextToken: token, FirewallType: types.FirewallTypeFirewall})
			if err != nil {
				return nil, err
			}
			if p.Firewalls == nil {
				c.Status = inventory.Incomplete
			}
			for _, f := range p.Firewalls {
				if err := visit(aws.ToString(f.FirewallArn)); err != nil {
					return nil, err
				}
			}
			return p.NextToken, nil
		case nfwPolicy:
			p, err := client.ListFirewallPolicies(ctx, &networkfirewall.ListFirewallPoliciesInput{NextToken: token})
			if err != nil {
				return nil, err
			}
			if p.FirewallPolicies == nil {
				c.Status = inventory.Incomplete
			}
			for _, policy := range p.FirewallPolicies {
				if err := visit(aws.ToString(policy.Arn)); err != nil {
					return nil, err
				}
			}
			return p.NextToken, nil
		default:
			p, err := client.ListRuleGroups(ctx, &networkfirewall.ListRuleGroupsInput{NextToken: token, Scope: types.ResourceManagedStatusAccount})
			if err != nil {
				return nil, err
			}
			if p.RuleGroups == nil {
				c.Status = inventory.Incomplete
			}
			for _, group := range p.RuleGroups {
				if err := visit(aws.ToString(group.Arn)); err != nil {
					return nil, err
				}
			}
			return p.NextToken, nil
		}
	})
}

func routingFirewallDetails(ctx context.Context, client *networkfirewallSDKReader, flags *sdkFlags, c *inventory.Collection, item *inventory.Resource, scope arn.ARN) error {
	p, err := client.DescribeFirewall(ctx, &networkfirewall.DescribeFirewallInput{FirewallArn: &item.ID})
	if err != nil {
		return err
	}
	f := p.Firewall
	if f == nil || aws.ToString(f.FirewallArn) != item.ID || p.FirewallStatus == nil || p.FirewallStatus.Status == "" {
		c.Status = inventory.Incomplete
		networkActive(item, false)
		return nil
	}
	item.Config["state"] = string(p.FirewallStatus.Status)
	item.VetControllers(firewallTagMap(f.Tags))
	flags.set(item.Config, "delete_protection", schemas.Firewall_DeleteProtection, 1, f.DeleteProtection)
	flags.set(item.Config, "firewall_policy_change_protection", schemas.Firewall_FirewallPolicyChangeProtection, 1, f.FirewallPolicyChangeProtection)
	flags.set(item.Config, "subnet_change_protection", schemas.Firewall_SubnetChangeProtection, 1, f.SubnetChangeProtection)
	networkActive(item, p.FirewallStatus.Status == types.FirewallStatusValueReady)
	routingFirewallReference(c, item, scope, "policy", nfwPolicy, aws.ToString(f.FirewallPolicyArn))
	if f.TransitGatewayId != nil {
		routingTarget(c, item, "gateway", "aws_ec2_transit_gateway", *f.TransitGatewayId, aws.ToString(f.TransitGatewayOwnerAccountId), "")
	} else {
		routingTarget(c, item, "vpc", "aws_vpc", aws.ToString(f.VpcId), "", "")
		if len(f.SubnetMappings) == 0 {
			c.Status = inventory.Incomplete
		}
		for _, subnet := range f.SubnetMappings {
			routingTarget(c, item, "subnet", "aws_subnet", aws.ToString(subnet.SubnetId), "", "")
		}
	}
	return nil
}

func routingPolicyDetails(ctx context.Context, client *networkfirewallSDKReader, c *inventory.Collection, item *inventory.Resource, scope arn.ARN) error {
	p, err := client.DescribeFirewallPolicy(ctx, &networkfirewall.DescribeFirewallPolicyInput{FirewallPolicyArn: &item.ID})
	if err != nil {
		return err
	}
	meta := p.FirewallPolicyResponse
	if meta == nil || aws.ToString(meta.FirewallPolicyArn) != item.ID || meta.FirewallPolicyStatus == "" || p.FirewallPolicy == nil {
		c.Status = inventory.Incomplete
		networkActive(item, false)
		return nil
	}
	item.Config["state"] = string(meta.FirewallPolicyStatus)
	item.VetControllers(firewallTagMap(meta.Tags))
	// The service evaluates by action unless a policy selects another order.
	order := types.RuleOrderDefaultActionOrder
	if engine := p.FirewallPolicy.StatefulEngineOptions; engine != nil && engine.RuleOrder != "" {
		order = engine.RuleOrder
	}
	item.Config["stateful_rule_order"] = string(order)
	stateful := p.FirewallPolicy.StatefulDefaultActions
	inventory.SetOptional(item.Config, "stateful_default_actions", routingFirewallActions(stateful), len(stateful) == 0)
	inventory.SetOptional(item.Config, "stateless_default_actions", routingFirewallActions(p.FirewallPolicy.StatelessDefaultActions), false)
	networkActive(item, meta.FirewallPolicyStatus == types.ResourceStatusActive)
	for _, group := range p.FirewallPolicy.StatefulRuleGroupReferences {
		routingFirewallReference(c, item, scope, "stateful", nfwGroup, aws.ToString(group.ResourceArn))
	}
	for _, group := range p.FirewallPolicy.StatelessRuleGroupReferences {
		routingFirewallReference(c, item, scope, "stateless", nfwGroup, aws.ToString(group.ResourceArn))
	}
	return nil
}

func firewallTagMap(list []types.Tag) map[string]string {
	return tagMap(list, func(t *types.Tag) (*string, *string) { return t.Key, t.Value })
}

// Custom actions have user-defined names. Report only that one is present.
func routingFirewallActions(actions []string) string {
	known := make([]string, len(actions))
	for i, action := range actions {
		known[i] = "custom"
		if strings.HasPrefix(action, "aws:") {
			known[i] = action
		}
	}
	return dataSet(known)
}

func routingFirewallReference(c *inventory.Collection, item *inventory.Resource, scope arn.ARN, relation, kind, id string) {
	a, ok := scopedFirewallARN(id, scope.Partition, scope.Region)
	if !ok || kind == nfwGroup && !strings.HasPrefix(a.Resource, relation+"-rulegroup/") {
		c.Status = inventory.Incomplete
		return
	}
	if kind == nfwGroup && a.AccountID == "aws-managed" {
		// Validate the resource path without treating the managed namespace
		// as a numeric account or a local state target.
		spec, _ := inventory.Lookup(nfwGroup)
		a.AccountID = scope.AccountID
		if !spec.StateID.MatchString(a.String()) {
			c.Status = inventory.Incomplete
			return
		}
		item.Dependencies = append(item.Dependencies, id)
		return
	}
	routingTarget(c, item, relation, kind, id, a.AccountID, a.Region)
}
