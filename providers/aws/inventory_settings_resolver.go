// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/route53resolver"
	"github.com/aws/aws-sdk-go-v2/service/route53resolver/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory(route53ResolverConfigResourceType, "route53resolver:ListResolverConfigs", inventoryResolverSettings)
	registerInventory(route53ResolverDNSSECConfigResourceType, "route53resolver:ListResolverDnssecConfigs", inventoryResolverSettings)
	registerInventory(route53ResolverFirewallConfigResourceType, "route53resolver:ListFirewallConfigs", inventoryResolverSettings)
	registerInventory(route53ResolverFirewallDomainListResourceType, "route53resolver:ListFirewallDomainLists", inventoryResolverSettings)
	registerInventory(route53ResolverFirewallRuleResourceType, "route53resolver:ListFirewallRuleGroups", inventoryResolverSettings)
}

func inventoryResolverSettings(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := route53resolver.NewFromConfig(cfg)
	s := resolverScope{dataScope{c, cfg.Region, account}, computeSeen{}}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case route53ResolverConfigResourceType:
			p, err := client.ListResolverConfigs(ctx, &route53resolver.ListResolverConfigsInput{NextToken: token})
			if err != nil || p.ResolverConfigs == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.ResolverConfigs {
				v := &p.ResolverConfigs[i]
				s.vpcSetting(v.Id, v.OwnerId, v.ResourceId, "autodefined_reverse", string(v.AutodefinedReverse), v.AutodefinedReverse == types.ResolverAutodefinedReverseStatusEnabled)
			}
			return p.NextToken, nil
		case route53ResolverDNSSECConfigResourceType:
			p, err := client.ListResolverDnssecConfigs(ctx, &route53resolver.ListResolverDnssecConfigsInput{NextToken: token})
			if err != nil || p.ResolverDnssecConfigs == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.ResolverDnssecConfigs {
				v := &p.ResolverDnssecConfigs[i]
				// To the provider, a disabled validation does not exist. The
				// row must still be valid to prove that.
				if v.ValidationStatus == types.ResolverDNSSECValidationStatusDisabled {
					if !computeID(c.Type, aws.ToString(v.Id)) || !s.seen.first(*v.Id) || !validDataAccount(aws.ToString(v.OwnerId)) || !computeID("aws_vpc", aws.ToString(v.ResourceId)) {
						c.Status = inventory.Incomplete
					}
				} else {
					s.vpcSetting(v.Id, v.OwnerId, v.ResourceId, "validation_status", string(v.ValidationStatus), false)
				}
			}
			return p.NextToken, nil
		case route53ResolverFirewallConfigResourceType:
			p, err := client.ListFirewallConfigs(ctx, &route53resolver.ListFirewallConfigsInput{NextToken: token})
			if err != nil || p.FirewallConfigs == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.FirewallConfigs {
				v := &p.FirewallConfigs[i]
				s.vpcSetting(v.Id, v.OwnerId, v.ResourceId, "firewall_fail_open", string(v.FirewallFailOpen), v.FirewallFailOpen == types.FirewallFailOpenStatusDisabled)
			}
			return p.NextToken, nil
		case route53ResolverFirewallDomainListResourceType:
			p, err := client.ListFirewallDomainLists(ctx, &route53resolver.ListFirewallDomainListsInput{NextToken: token})
			if err != nil || p.FirewallDomainLists == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.FirewallDomainLists {
				if err := s.domainList(ctx, client, &p.FirewallDomainLists[i]); err != nil {
					return nil, err
				}
			}
			return p.NextToken, nil
		case route53ResolverFirewallRuleResourceType:
			p, err := client.ListFirewallRuleGroups(ctx, &route53resolver.ListFirewallRuleGroupsInput{NextToken: token})
			if err != nil || p.FirewallRuleGroups == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.FirewallRuleGroups {
				if err := s.firewallRules(ctx, client, &p.FirewallRuleGroups[i]); err != nil {
					return nil, err
				}
			}
			return p.NextToken, nil
		}
		return nil, errResolverMetadata
	})
}

// vpcSetting records a setting that every VPC has. Nobody can tell a chosen
// default from an untouched one.
func (s resolverScope) vpcSetting(id, owner, vpc *string, field, value string, standard bool) {
	r := s.item(id, aws.ToString(owner), false, map[string]string{field: value})
	if computeID("aws_vpc", aws.ToString(vpc)) {
		networkLink(r, "vpc", "aws_vpc", *vpc, aws.ToString(owner))
	} else {
		s.c.Status = inventory.Incomplete
	}
	if standard && r.Ownership == "account" {
		r.Ownership, r.Evidence = "unknown", []string{"default-setting"}
	}
}

// The detail adds the number of domains. Their names stay out.
func (s resolverScope) domainList(ctx context.Context, client *route53resolver.Client, v *types.FirewallDomainListMetadata) error {
	managed := aws.ToString(v.ManagedOwnerName) != ""
	fields := map[string]string{"status": string(v.Status)}
	owner := ""
	if !managed {
		if owner = s.owner(v.Arn, "firewall-domain-list/"+aws.ToString(v.Id)); owner == "" {
			s.c.Status = inventory.Incomplete
		}
	}
	r := s.item(v.Id, owner, managed, fields)
	r.Name = aws.ToString(v.Name)
	if r.ID == "" || managed {
		return nil // AWS or Firewall Manager maintains the list.
	}
	out, err := client.GetFirewallDomainList(ctx, &route53resolver.GetFirewallDomainListInput{FirewallDomainListId: v.Id})
	if err != nil {
		networkActive(r, false)
		return sharedChildError(s.c, err)
	}
	list := out.FirewallDomainList
	if list == nil || aws.ToString(list.Id) != r.ID || list.Arn != nil && *list.Arn != aws.ToString(v.Arn) || aws.ToString(list.ManagedOwnerName) != "" || list.Status == "" {
		networkActive(r, false)
		s.c.Status = inventory.Incomplete
		return nil
	}
	r.Config["status"] = string(list.Status)
	dataInt(r.Config, "domain_count", list.DomainCount, false)
	networkActive(r, list.Status == types.FirewallDomainListStatusComplete)
	return nil
}

// Only the owner of a group can change its rules.
func (s resolverScope) firewallRules(ctx context.Context, client *route53resolver.Client, group *types.FirewallRuleGroupMetadata) error {
	parent := aws.ToString(group.Id)
	if !computeID(route53ResolverFirewallRuleGroupResourceType, parent) || !s.seen.first(parent) || !validDataAccount(aws.ToString(group.OwnerId)) || group.Arn != nil && s.owner(group.Arn, "firewall-rule-group/"+parent) != *group.OwnerId {
		s.c.Status = inventory.Incomplete
		return nil
	}
	if *group.OwnerId != s.account {
		return nil
	}
	err := inventoryPages(ctx, s.c, func(token *string) (*string, error) {
		p, err := client.ListFirewallRules(ctx, &route53resolver.ListFirewallRulesInput{FirewallRuleGroupId: &parent, NextToken: token})
		if err != nil || p.FirewallRules == nil {
			return nil, resolverPageError(err)
		}
		for i := range p.FirewallRules {
			v := &p.FirewallRules[i]
			// A rule has a domain list or, if it is an advanced one, an ID of its own.
			list, threat := aws.ToString(v.FirewallDomainListId), aws.ToString(v.FirewallThreatProtectionId)
			if aws.ToString(v.FirewallRuleGroupId) != parent || (list == "") == (threat == "") || list != "" && !computeID(route53ResolverFirewallDomainListResourceType, list) {
				s.c.Status = inventory.Incomplete
				continue
			}
			fields := map[string]string{"action": string(v.Action)}
			block := v.Action == types.ActionBlock
			override := block && v.BlockResponse == types.BlockResponseOverride
			dataInt(fields, "priority", v.Priority, false)
			inventory.SetOptional(fields, "block_response", string(v.BlockResponse), v.Action != "" && !block)
			// The domain of an override can name an internal host.
			inventory.SetOptional(fields, "block_override_dns_type", string(v.BlockOverrideDnsType), v.Action != "" && !override)
			dataInt(fields, "block_override_ttl", v.BlockOverrideTtl, v.Action != "" && !override)
			advanced := v.DnsThreatProtection != ""
			inventory.SetOptional(fields, "dns_threat_protection", string(v.DnsThreatProtection), true)
			inventory.SetOptional(fields, "confidence_threshold", string(v.ConfidenceThreshold), !advanced)
			inventory.SetOptional(fields, "firewall_domain_redirection_action", string(v.FirewallDomainRedirectionAction), advanced)
			id := route53ResolverFirewallRuleImportID(parent, route53ResolverFirewallRuleIdentifier(*v))
			r := s.item(&id, s.account, false, fields)
			r.Name = aws.ToString(v.Name)
			networkLink(r, "rule-group", route53ResolverFirewallRuleGroupResourceType, parent, "")
			networkLink(r, "domain-list", route53ResolverFirewallDomainListResourceType, list, "")
		}
		return p.NextToken, nil
	})
	if err != nil {
		return sharedChildError(s.c, err)
	}
	return nil
}
