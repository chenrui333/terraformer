// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/route53resolver"
	"github.com/aws/aws-sdk-go-v2/service/route53resolver/types"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory(route53ResolverEndpointResourceType, "route53resolver:ListResolverEndpoints", inventoryResolver)
	registerInventory(route53ResolverRuleResourceType, "route53resolver:ListResolverRules", inventoryResolver)
	registerInventory(route53ResolverRuleAssociationResourceType, "route53resolver:ListResolverRuleAssociations", inventoryResolver)
	registerInventory(route53ResolverQueryLogConfigResourceType, "route53resolver:ListResolverQueryLogConfigs", inventoryResolver)
	registerInventory(route53ResolverQueryLogConfigAssociationResourceType, "route53resolver:ListResolverQueryLogConfigAssociations", inventoryResolver)
	registerInventory(route53ResolverFirewallRuleGroupResourceType, "route53resolver:ListFirewallRuleGroups", inventoryResolver)
	registerInventory(route53ResolverFirewallRuleGroupAssociationResourceType, "route53resolver:ListFirewallRuleGroupAssociations", inventoryResolver)
}

var errResolverMetadata = errors.New("missing or inconsistent Resolver inventory metadata")

func inventoryResolver(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := route53resolver.NewFromConfig(cfg)
	s := resolverScope{dataScope{c, cfg.Region, account}, computeSeen{}}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case route53ResolverEndpointResourceType:
			p, err := client.ListResolverEndpoints(ctx, &route53resolver.ListResolverEndpointsInput{NextToken: token})
			if err != nil || p.ResolverEndpoints == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.ResolverEndpoints {
				s.endpoint(&p.ResolverEndpoints[i])
			}
			return p.NextToken, nil
		case route53ResolverRuleResourceType:
			p, err := client.ListResolverRules(ctx, &route53resolver.ListResolverRulesInput{NextToken: token})
			if err != nil || p.ResolverRules == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.ResolverRules {
				s.rule(&p.ResolverRules[i])
			}
			return p.NextToken, nil
		case route53ResolverRuleAssociationResourceType:
			p, err := client.ListResolverRuleAssociations(ctx, &route53resolver.ListResolverRuleAssociationsInput{NextToken: token})
			if err != nil || p.ResolverRuleAssociations == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.ResolverRuleAssociations {
				v := &p.ResolverRuleAssociations[i]
				r := s.item(v.Id, "", route53ResolverRuleAssociationSystemDefined(v), map[string]string{"status": string(v.Status)})
				networkLink(r, "rule", route53ResolverRuleResourceType, aws.ToString(v.ResolverRuleId), "")
				networkLink(r, "vpc", "aws_vpc", aws.ToString(v.VPCId), "")
			}
			return p.NextToken, nil
		case route53ResolverQueryLogConfigResourceType:
			p, err := client.ListResolverQueryLogConfigs(ctx, &route53resolver.ListResolverQueryLogConfigsInput{NextToken: token})
			if err != nil || p.ResolverQueryLogConfigs == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.ResolverQueryLogConfigs {
				s.queryLog(&p.ResolverQueryLogConfigs[i])
			}
			return p.NextToken, nil
		case route53ResolverQueryLogConfigAssociationResourceType:
			p, err := client.ListResolverQueryLogConfigAssociations(ctx, &route53resolver.ListResolverQueryLogConfigAssociationsInput{NextToken: token})
			if err != nil || p.ResolverQueryLogConfigAssociations == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.ResolverQueryLogConfigAssociations {
				v := &p.ResolverQueryLogConfigAssociations[i]
				r := s.item(v.Id, "", false, map[string]string{"status": string(v.Status)})
				networkLink(r, "query-log-config", route53ResolverQueryLogConfigResourceType, aws.ToString(v.ResolverQueryLogConfigId), "")
				networkLink(r, "vpc", "aws_vpc", aws.ToString(v.ResourceId), "")
			}
			return p.NextToken, nil
		case route53ResolverFirewallRuleGroupResourceType:
			p, err := client.ListFirewallRuleGroups(ctx, &route53resolver.ListFirewallRuleGroupsInput{NextToken: token})
			if err != nil || p.FirewallRuleGroups == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.FirewallRuleGroups {
				if err := s.firewallGroup(ctx, client, &p.FirewallRuleGroups[i]); err != nil {
					return nil, err
				}
			}
			return p.NextToken, nil
		case route53ResolverFirewallRuleGroupAssociationResourceType:
			p, err := client.ListFirewallRuleGroupAssociations(ctx, &route53resolver.ListFirewallRuleGroupAssociationsInput{NextToken: token})
			if err != nil || p.FirewallRuleGroupAssociations == nil {
				return nil, resolverPageError(err)
			}
			for i := range p.FirewallRuleGroupAssociations {
				s.firewallAssociation(&p.FirewallRuleGroupAssociations[i])
			}
			return p.NextToken, nil
		}
		return nil, errResolverMetadata
	})
}

// A successful response without its list does not establish absence.
func resolverPageError(err error) error {
	if err == nil {
		return errResolverMetadata
	}
	return err
}

type resolverScope struct {
	dataScope
	seen computeSeen
}

// item never returns nil, so that callers can add links without a check.
func (s resolverScope) item(raw *string, owner string, managed bool, fields map[string]string) *inventory.Resource {
	id := aws.ToString(raw)
	if !s.seen.first(id) {
		s.c.Status = inventory.Incomplete
		return &inventory.Resource{}
	}
	for field, value := range fields {
		if value == "" {
			delete(fields, field)
		}
	}
	if r := networkItem(s.c, s.account, id, owner, managed, fields); r != nil {
		return r
	}
	return &inventory.Resource{}
}

// owner reads the account in an ARN that must name exactly this object.
func (s resolverScope) owner(raw *string, resource string) string {
	a, err := arn.Parse(aws.ToString(raw))
	if err != nil || a.Service != "route53resolver" || a.Region != s.region || a.Partition != inventory.AWSPartition(s.region) || a.Resource != resource || !validDataAccount(a.AccountID) {
		return ""
	}
	return a.AccountID
}

func (s resolverScope) endpoint(v *types.ResolverEndpoint) {
	fields := map[string]string{"status": string(v.Status), "direction": string(v.Direction), "resolver_endpoint_type": string(v.ResolverEndpointType), "protocols": dataSet(v.Protocols)}
	dataInt(fields, "ip_address_count", v.IpAddressCount, false)
	dataBool(fields, "rni_enhanced_metrics_enabled", v.RniEnhancedMetricsEnabled)
	dataBool(fields, "target_name_server_metrics_enabled", v.TargetNameServerMetricsEnabled)
	r := s.item(v.Id, s.owner(v.Arn, "resolver-endpoint/"+aws.ToString(v.Id)), false, fields)
	r.Name = aws.ToString(v.Name)
	networkActive(r, v.Status == types.ResolverEndpointStatusOperational)
	networkLink(r, "vpc", "aws_vpc", aws.ToString(v.HostVPCId), "")
	for _, id := range v.SecurityGroupIds {
		networkLink(r, "security-group", "aws_security_group", id, "")
	}
}

func (s resolverScope) rule(v *types.ResolverRule) {
	owner, managed := aws.ToString(v.OwnerId), route53ResolverRuleSystemDefined(v)
	sharedWithCaller := v.ShareStatus == types.ShareStatusSharedWithMe
	// AWS documents OwnerId as the account that a rule is shared with, so the
	// caller's own ID proves ownership only together with the share status.
	switch {
	case managed:
		owner = "" // The service writes its own name here.
	case v.ShareStatus == types.ShareStatusSharedByMe:
		owner = s.account
	case v.ShareStatus != types.ShareStatusNotShared && owner == s.account:
		owner = ""
	}
	fields := map[string]string{"status": string(v.Status), "rule_type": string(v.RuleType), "domain_name": aws.ToString(v.DomainName), "share_status": string(v.ShareStatus)}
	// Only forwarding rules have targets. Their addresses are not recorded.
	if v.RuleType != types.RuleTypeOptionForward {
		inventory.SetOptional(fields, "target_count", "", v.RuleType != "")
	} else if v.TargetIps != nil {
		fields["target_count"] = strconv.Itoa(len(v.TargetIps))
	}
	r := s.item(v.Id, owner, managed, fields)
	r.Name = aws.ToString(v.Name)
	if sharedWithCaller && owner == "" && !managed {
		r.Ownership, r.Evidence = "external", []string{"shared-with-caller"}
	}
	networkActive(r, v.Status == types.ResolverRuleStatusComplete)
	networkLink(r, "endpoint", route53ResolverEndpointResourceType, aws.ToString(v.ResolverEndpointId), owner)
}

func (s resolverScope) queryLog(v *types.ResolverQueryLogConfig) {
	fields := map[string]string{"status": string(v.Status), "share_status": string(v.ShareStatus)}
	target, err := arn.Parse(aws.ToString(v.DestinationArn))
	if err != nil || target.Partition != inventory.AWSPartition(s.region) {
		s.c.Status = inventory.Incomplete
	} else {
		fields["destination_service"] = target.Service
	}
	r := s.item(v.Id, aws.ToString(v.OwnerId), false, fields)
	r.Name = aws.ToString(v.Name)
	networkActive(r, v.Status == types.ResolverQueryLogConfigStatusCreated)
	// A bucket ARN has no region or account, so it cannot become a link.
	if group := computeLogGroup(target); group != "" {
		r.Links = append(r.Links, inventory.Link{Relation: "destination", Type: "aws_cloudwatch_log_group", ID: group, Account: target.AccountID, Region: target.Region})
	}
}

// computeLogGroup returns the group that an ARN names, or nothing.
func computeLogGroup(target arn.ARN) string {
	name, ok := strings.CutPrefix(strings.TrimSuffix(target.Resource, ":*"), "log-group:")
	if !ok || target.Service != "logs" || !validDataAccount(target.AccountID) || inventory.AWSPartition(target.Region) != target.Partition || !computeID("aws_cloudwatch_log_group", name) {
		return ""
	}
	return name
}

// The list omits the status and rule count. The detail adds no rule contents.
func (s resolverScope) firewallGroup(ctx context.Context, client *route53resolver.Client, v *types.FirewallRuleGroupMetadata) error {
	fields := map[string]string{"share_status": string(v.ShareStatus)}
	r := s.item(v.Id, aws.ToString(v.OwnerId), false, fields)
	if r.ID == "" {
		return nil
	}
	r.Name = aws.ToString(v.Name)
	out, err := client.GetFirewallRuleGroup(ctx, &route53resolver.GetFirewallRuleGroupInput{FirewallRuleGroupId: v.Id})
	if err != nil {
		networkActive(r, false)
		return sharedChildError(s.c, err)
	}
	group := out.FirewallRuleGroup
	if group == nil || aws.ToString(group.Id) != r.ID || group.Status == "" {
		networkActive(r, false)
		s.c.Status = inventory.Incomplete
		return nil
	}
	r.Config["status"] = string(group.Status)
	dataInt(r.Config, "rule_count", group.RuleCount, false)
	networkActive(r, group.Status == types.FirewallRuleGroupStatusComplete)
	return nil
}

func (s resolverScope) firewallAssociation(v *types.FirewallRuleGroupAssociation) {
	fields := map[string]string{"status": string(v.Status), "mutation_protection": string(v.MutationProtection)}
	dataInt(fields, "priority", v.Priority, false)
	// Firewall Manager creates associations that nobody else can change.
	managed := aws.ToString(v.ManagedOwnerName) != ""
	r := s.item(v.Id, s.owner(v.Arn, "firewall-rule-group-association/"+aws.ToString(v.Id)), managed, fields)
	r.Name = aws.ToString(v.Name)
	networkActive(r, v.Status == types.FirewallRuleGroupAssociationStatusComplete)
	networkLink(r, "rule-group", route53ResolverFirewallRuleGroupResourceType, aws.ToString(v.FirewallRuleGroupId), "")
	networkLink(r, "vpc", "aws_vpc", aws.ToString(v.VpcId), "")
}
