// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/networkfirewall"
	"github.com/aws/aws-sdk-go-v2/service/networkfirewall/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type NetworkFirewallGenerator struct {
	AWSService
}

const (
	nfwFirewall = "aws_networkfirewall_firewall"
	nfwPolicy   = "aws_networkfirewall_firewall_policy"
	nfwGroup    = "aws_networkfirewall_rule_group"
)

func (g *NetworkFirewallGenerator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	account, err := g.getAccountNumber(config)
	if err != nil {
		return err
	}
	if StringValue(account) == "" {
		return fmt.Errorf("missing account ID for Network Firewall discovery")
	}
	svc := (*networkfirewallSDKReader)(networkfirewall.NewFromConfig(config))
	for _, kind := range []string{nfwFirewall, nfwPolicy, nfwGroup} {
		if !selectsAWSResource(g.Filter, []string{"networkfirewall_"}, normalizeAWSFilterServiceName(kind)) {
			continue
		}
		visit := func(id string) error {
			if !ownedFirewallARN(id, kind, *account, config.Region) {
				return nil
			}
			_, name, _ := strings.Cut(id, "/")
			if kind == nfwFirewall && strings.HasPrefix(name, "FMManagedNetworkFirewall") ||
				kind == nfwPolicy && strings.HasPrefix(name, "FMManagedNetworkFirewallPolicy") {
				return g.skipResource(importreport.ReasonOwnership, kind, id, "AWS Firewall Manager owns this resource")
			}
			ok, err := describeNetworkFirewall(svc, kind, id)
			if err != nil {
				return fmt.Errorf("describe %s %s: %w", kind, id, err)
			}
			if ok {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, id, kind, "aws", []string{"tags."}))
			}
			return nil
		}
		if ids := awsTypedIDFilterValues(g.Filter, kind); len(ids) != 0 {
			for _, id := range slices.Sorted(maps.Keys(ids)) {
				if err := visit(id); err != nil {
					return err
				}
			}
		} else if err := listNetworkFirewall(svc, kind, visit); err != nil {
			return err
		}
	}
	return nil
}

func ownedFirewallARN(id, kind, account, region string) bool {
	a, err := arn.Parse(id)
	if err != nil || a.Service != "network-firewall" || a.AccountID != account || a.Region != region {
		return false
	}
	resource, name, _ := strings.Cut(a.Resource, "/")
	if name == "" {
		return false
	}
	switch kind {
	case nfwFirewall:
		return resource == "firewall"
	case nfwPolicy:
		return resource == "firewall-policy"
	case nfwGroup:
		return resource == "stateful-rulegroup" || resource == "stateless-rulegroup"
	}
	return false
}

func listNetworkFirewall(svc *networkfirewallSDKReader, kind string, visit func(string) error) error {
	seen := awsPageTokens{}
	switch kind {
	case nfwFirewall:
		pages := networkfirewall.NewListFirewallsPaginator(svc, &networkfirewall.ListFirewallsInput{FirewallType: types.FirewallTypeFirewall})
		for pages.HasMorePages() {
			page, err := pages.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := seen.check("ListFirewalls", page.NextToken, false); err != nil {
				return err
			}
			for _, item := range page.Firewalls {
				if err := visit(StringValue(item.FirewallArn)); err != nil {
					return err
				}
			}
		}
	case nfwPolicy:
		pages := networkfirewall.NewListFirewallPoliciesPaginator(svc, &networkfirewall.ListFirewallPoliciesInput{})
		for pages.HasMorePages() {
			page, err := pages.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := seen.check("ListFirewallPolicies", page.NextToken, false); err != nil {
				return err
			}
			for _, item := range page.FirewallPolicies {
				if err := visit(StringValue(item.Arn)); err != nil {
					return err
				}
			}
		}
	case nfwGroup:
		pages := networkfirewall.NewListRuleGroupsPaginator(svc, &networkfirewall.ListRuleGroupsInput{Scope: types.ResourceManagedStatusAccount})
		for pages.HasMorePages() {
			page, err := pages.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := seen.check("ListRuleGroups", page.NextToken, false); err != nil {
				return err
			}
			for _, item := range page.RuleGroups {
				if err := visit(StringValue(item.Arn)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func describeNetworkFirewall(svc *networkfirewallSDKReader, kind, id string) (bool, error) {
	switch kind {
	case nfwFirewall:
		out, err := svc.DescribeFirewall(context.TODO(), &networkfirewall.DescribeFirewallInput{FirewallArn: aws.String(id)})
		if err != nil {
			return false, err
		}
		f := out.Firewall
		return f != nil && StringValue(f.FirewallArn) == id && f.IgwFirewallConfiguration == nil &&
			out.FirewallStatus != nil && out.FirewallStatus.Status == types.FirewallStatusValueReady &&
			StringValue(f.FirewallPolicyArn) != "" && ((StringValue(f.VpcId) != "" && len(f.SubnetMappings) != 0) ||
			(StringValue(f.TransitGatewayId) != "" && len(f.AvailabilityZoneMappings) != 0)), nil
	case nfwPolicy:
		out, err := svc.DescribeFirewallPolicy(context.TODO(), &networkfirewall.DescribeFirewallPolicyInput{FirewallPolicyArn: aws.String(id)})
		if err != nil {
			return false, err
		}
		p := out.FirewallPolicyResponse
		return p != nil && StringValue(p.FirewallPolicyArn) == id && p.FirewallPolicyStatus == types.ResourceStatusActive &&
			out.FirewallPolicy != nil && len(out.FirewallPolicy.StatelessDefaultActions) != 0 && len(out.FirewallPolicy.StatelessFragmentDefaultActions) != 0, nil
	case nfwGroup:
		out, err := svc.DescribeRuleGroup(context.TODO(), &networkfirewall.DescribeRuleGroupInput{RuleGroupArn: aws.String(id)})
		if err != nil {
			return false, err
		}
		r := out.RuleGroupResponse
		return r != nil && StringValue(r.RuleGroupArn) == id && r.RuleGroupStatus == types.ResourceStatusActive &&
			aws.ToInt32(r.Capacity) > 0 && out.RuleGroup != nil && out.RuleGroup.RulesSource != nil, nil
	}
	return false, fmt.Errorf("unknown Network Firewall type %s", kind)
}

func (g *NetworkFirewallGenerator) PostConvertHook() error {
	for i := range g.Resources {
		r := &g.Resources[i]
		delete(r.Item, "tags_all")
		switch r.InstanceInfo.Type {
		case nfwGroup:
			// A stateless catch-all still requires an empty match_attributes block.
			if err := restoreAWSBlocks(r); err != nil {
				return err
			}
		case nfwPolicy:
			// Default action ordering has no priority. The SDK flattens the
			// omitted integer to zero, which is not a valid explicit priority.
			for _, policy := range nestedBlocks(r.Item, "firewall_policy") {
				for _, reference := range nestedBlocks(policy, "stateful_rule_group_reference") {
					if fmt.Sprint(reference["priority"]) == "0" {
						delete(reference, "priority")
					}
				}
			}
		}
	}
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}
