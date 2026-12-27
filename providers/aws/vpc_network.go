// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	flowKind    = "aws_flow_log"
	prefixKind  = "aws_ec2_managed_prefix_list"
	dhcpKind    = "aws_vpc_dhcp_options"
	bindingKind = "aws_vpc_dhcp_options_association"
	egressKind  = "aws_egress_only_internet_gateway"
)

type vpcNetworkGenerator struct{ AWSService }

func (g *vpcNetworkGenerator) InitResources() error {
	cfg, err := g.generateConfig()
	if err != nil {
		return err
	}
	account, err := g.getAccountNumber(cfg)
	if err != nil {
		return err
	}
	if aws.ToString(account) == "" {
		return errors.New("missing account ID for VPC network discovery")
	}
	return g.discover((*ec2SDKReader)(ec2.NewFromConfig(cfg)), *account, cfg.Region)
}

func (g *vpcNetworkGenerator) PostConvertHook() error {
	// EC2 log formats use ${field} placeholders, not Terraform references.
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}

func (g *vpcNetworkGenerator) add(kind, id string) {
	if id != "" {
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(id, id, kind, "aws", IgwAllowEmptyValues))
	}
}

func (g *vpcNetworkGenerator) discover(svc *ec2SDKReader, account, region string) error {
	family := []string{flowKind, prefixKind, dhcpKind, bindingKind, egressKind}
	for i, kind := range family {
		family[i] = normalizeAWSFilterServiceName(kind)
	}
	want := func(kind string) bool {
		return selectsAWSResource(g.Filter, family, normalizeAWSFilterServiceName(kind))
	}
	ids := func(kind string) []string {
		return slices.Sorted(maps.Keys(awsLookupValues(g.Filter, normalizeAWSFilterServiceName(kind), "id")))
	}
	if want(prefixKind) {
		p := ec2.NewDescribeManagedPrefixListsPaginator(svc, &ec2.DescribeManagedPrefixListsInput{PrefixListIds: ids(prefixKind)})
		seen := awsPageTokens{}
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := seen.check("DescribeManagedPrefixLists", page.NextToken, false); err != nil {
				return err
			}
			for _, list := range page.PrefixLists {
				id := aws.ToString(list.PrefixListId)
				if aws.ToString(list.OwnerId) != account {
					g.countForeign(prefixKind, id)
					continue
				}
				if aws.ToBool(list.IpamPrefixListResolverSyncEnabled) || aws.ToString(list.IpamPrefixListResolverTargetId) != "" {
					g.countKept(importreport.ReasonUnsupported, prefixKind, id) // IPAM writes its entries, and Terraform would, too
					continue
				}
				switch list.State {
				case types.PrefixListStateCreateComplete, types.PrefixListStateModifyComplete, types.PrefixListStateRestoreComplete:
					g.add(prefixKind, id)
				default:
					g.countUnready(false, prefixKind, id, awsStateReason(string(list.State)))
				}
			}
		}
	}
	// Neither flow logs nor egress-only gateways carry an OwnerId. Join them
	// to the caller's available VPCs, never to a participant's shared VPC.
	vpcs := map[string]string{}
	unavailable := map[string]bool{}
	if want(flowKind) || want(egressKind) || want(bindingKind) {
		input := &ec2.DescribeVpcsInput{Filters: []types.Filter{{Name: aws.String("owner-id"), Values: []string{account}}}}
		if !want(flowKind) && !want(egressKind) {
			input.VpcIds = slices.Sorted(maps.Keys(awsLookupValues(g.Filter, normalizeAWSFilterServiceName(bindingKind), "vpc_id")))
			if bindings := ids(bindingKind); len(bindings) > 0 {
				input.VpcIds = nil
				for _, id := range bindings {
					if _, suffix, ok := strings.Cut(id, "-vpc-"); ok {
						input.VpcIds = append(input.VpcIds, "vpc-"+suffix)
					}
				}
				if len(input.VpcIds) == 0 && !want(dhcpKind) {
					return nil
				}
			}
		}
		p := ec2.NewDescribeVpcsPaginator(svc, input)
		seen := awsPageTokens{}
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := seen.check("DescribeVpcs", page.NextToken, false); err != nil {
				return err
			}
			for _, vpc := range page.Vpcs {
				if id := aws.ToString(vpc.VpcId); id != "" && aws.ToString(vpc.OwnerId) == account {
					if vpc.State == types.VpcStateAvailable {
						vpcs[id] = aws.ToString(vpc.DhcpOptionsId)
					} else {
						unavailable[id] = true
					}
				}
			}
		}
	}
	if want(dhcpKind) || want(bindingKind) {
		options := awsLookupValues(g.Filter, normalizeAWSFilterServiceName(dhcpKind), "id")
		if want(bindingKind) && (!want(dhcpKind) || options != nil) {
			if options == nil {
				options = map[string]bool{}
			}
			for _, id := range vpcs {
				if strings.HasPrefix(id, "dopt-") {
					options[id] = true
				}
			}
		}
		if options == nil || len(options) > 0 {
			if err := g.dhcp(svc, account, region, slices.Sorted(maps.Keys(options)), vpcs, want(dhcpKind), want(bindingKind)); err != nil {
				return err
			}
		}
	}
	if want(flowKind) {
		p := ec2.NewDescribeFlowLogsPaginator(svc, &ec2.DescribeFlowLogsInput{FlowLogIds: ids(flowKind)})
		seen := awsPageTokens{}
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := seen.check("DescribeFlowLogs", page.NextToken, false); err != nil {
				return err
			}
			for _, flow := range page.FlowLogs {
				target := aws.ToString(flow.ResourceId)
				if _, owned := vpcs[target]; !owned {
					// The account's own subnets, interfaces and gateways have
					// flow logs too. Only a VPC that is missing from the
					// account's list belongs to someone else.
					reason := importreport.ReasonUnsupported
					switch {
					case unavailable[target]:
						reason = importreport.ReasonNotReady
					case strings.HasPrefix(target, "vpc-"):
						reason = importreport.ReasonOwnership
					}
					if err := g.skipResource(reason, flowKind, aws.ToString(flow.FlowLogId), "only logs on available, account-owned VPCs can be imported"); err != nil {
						return err
					}
					continue
				}
				if aws.ToString(flow.FlowLogStatus) == "ACTIVE" && flow.TrafficType != "" && (aws.ToString(flow.LogDestination) != "" || flow.LogDestinationType == types.LogDestinationTypeCloudWatchLogs && aws.ToString(flow.LogGroupName) != "") {
					g.add(flowKind, aws.ToString(flow.FlowLogId))
				} else {
					g.CountSkipped(importreport.ReasonNotReady, flowKind, aws.ToString(flow.FlowLogId))
				}
			}
		}
	}
	if len(vpcs) != 0 && want(egressKind) {
		p := ec2.NewDescribeEgressOnlyInternetGatewaysPaginator(svc, &ec2.DescribeEgressOnlyInternetGatewaysInput{EgressOnlyInternetGatewayIds: ids(egressKind)})
		seen := awsPageTokens{}
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := seen.check("DescribeEgressOnlyInternetGateways", page.NextToken, false); err != nil {
				return err
			}
			for _, gateway := range page.EgressOnlyInternetGateways {
				id := aws.ToString(gateway.EgressOnlyInternetGatewayId)
				if len(gateway.Attachments) != 1 {
					g.countKept(importreport.ReasonNotReady, egressKind, id)
					continue
				}
				vpc, state := aws.ToString(gateway.Attachments[0].VpcId), gateway.Attachments[0].State
				_, owned := vpcs[vpc]
				switch {
				case unavailable[vpc]:
					g.countKept(importreport.ReasonNotReady, egressKind, id)
				case !owned:
					g.countForeign(egressKind, id)
				case state != types.AttachmentStatusAttached:
					g.countUnready(false, egressKind, id, awsStateReason(string(state)))
				default:
					g.add(egressKind, id)
				}
			}
		}
	}
	return nil
}

func (g *vpcNetworkGenerator) dhcp(svc *ec2SDKReader, account, region string, ids []string, vpcs map[string]string, sets, bindings bool) error {
	custom := map[string]bool{}
	var defaults, undecided []string
	p := ec2.NewDescribeDhcpOptionsPaginator(svc, &ec2.DescribeDhcpOptionsInput{DhcpOptionsIds: ids})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("DescribeDhcpOptions", page.NextToken, false); err != nil {
			return err
		}
		for _, option := range page.DhcpOptions {
			id := aws.ToString(option.DhcpOptionsId)
			if aws.ToString(option.OwnerId) != account {
				g.countForeign(dhcpKind, id)
				continue
			}
			if id == "" || !customDHCP(option.DhcpConfigurations, region) {
				switch {
				case !sets || id == "":
				case !knownDHCP(option.DhcpConfigurations):
					g.countKept(importreport.ReasonUnsupported, dhcpKind, id)
				case defaultDHCP(option.DhcpConfigurations, region):
					defaults = append(defaults, id)
				default:
					undecided = append(undecided, id)
				}
				continue
			}
			if sets {
				g.add(dhcpKind, id)
			}
			if bindings {
				custom[id] = true
			}
		}
	}
	// Each Region has a default set, so the only one with its values must be it.
	// A user can have created one of several, or the only one of a partial list.
	if len(ids) == 0 && len(defaults) == 1 {
		g.countKept(importreport.ReasonProviderManaged, dhcpKind, defaults[0])
	} else {
		undecided = append(undecided, defaults...)
	}
	for _, id := range undecided {
		log.Printf("Skipping %s %s: it has default values, and EC2 does not say if AWS or you created it", dhcpKind, id)
		g.countKept(importreport.ReasonOperatorInput, dhcpKind, id)
	}
	if bindings {
		for _, vpc := range slices.Sorted(maps.Keys(vpcs)) {
			if option := vpcs[vpc]; custom[option] {
				// The provider importer takes vpc-ID but Read parses the expanded state ID.
				g.add(bindingKind, option+"-"+vpc)
			}
		}
	}
	return nil
}

// knownDHCP reports whether the provider can express every option of a set.
func knownDHCP(config []types.DhcpConfiguration) bool {
	return !slices.ContainsFunc(config, func(option types.DhcpConfiguration) bool {
		switch aws.ToString(option.Key) {
		case "domain-name", "domain-name-servers", "ntp-servers", "netbios-name-servers", "netbios-node-type", "ipv6-address-preferred-lease-time":
			return false
		}
		return true
	})
}

// EC2 has no default flag for DHCP sets. Only claim a set with demonstrably
// custom configuration, even if the default was tagged or is no longer bound.
func customDHCP(config []types.DhcpConfiguration, region string) bool {
	custom := false
	for _, option := range config {
		for _, item := range option.Values {
			value := aws.ToString(item.Value)
			if value == "" {
				continue
			}
			switch aws.ToString(option.Key) {
			case "domain-name":
				custom = custom || (value != "ec2.internal" && value != region+".compute.internal")
			case "domain-name-servers":
				custom = custom || value != "AmazonProvidedDNS"
			case "ntp-servers", "netbios-name-servers", "netbios-node-type", "ipv6-address-preferred-lease-time":
				custom = true
			default:
				return false
			}
		}
	}
	return custom
}

// defaultDHCP reports whether a set has exactly the values of the Region's
// default set.
func defaultDHCP(config []types.DhcpConfiguration, region string) bool {
	domain := region + ".compute.internal"
	if region == "us-east-1" {
		domain = "ec2.internal"
	}
	want := map[string]string{"domain-name": domain, "domain-name-servers": "AmazonProvidedDNS"}
	for _, option := range config {
		key := aws.ToString(option.Key)
		if len(option.Values) != 1 || want[key] == "" || aws.ToString(option.Values[0].Value) != want[key] {
			return false
		}
		delete(want, key)
	}
	return len(want) == 0
}
