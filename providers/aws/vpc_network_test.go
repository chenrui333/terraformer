// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ram/types"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Only a VPC that the account does not have proves that the log is not ours.
func TestNetworkFlowLogSkipReasons(t *testing.T) {
	s := discoveryService(func(req *http.Request) (*http.Response, error) {
		if err := req.ParseForm(); err != nil {
			return nil, err
		}
		if req.Form.Get("Action") == "DescribeVpcs" {
			return discoveryXML(200, `<DescribeVpcsResponse><vpcSet>
				<item><vpcId>vpc-one</vpcId><ownerId>123456789012</ownerId><state>available</state></item>
				<item><vpcId>vpc-new</vpcId><ownerId>123456789012</ownerId><state>pending</state></item></vpcSet></DescribeVpcsResponse>`)
		}
		var logs strings.Builder
		for _, target := range []string{"vpc-one", "vpc-new", "vpc-shared", "subnet-1", "eni-1", "tgw-1"} {
			logs.WriteString("<item><flowLogId>fl-" + target + "</flowLogId><resourceId>" + target + `</resourceId><flowLogStatus>ACTIVE</flowLogStatus>
				<trafficType>ALL</trafficType><logDestination>arn:aws:s3:::logs</logDestination></item>`)
		}
		return discoveryXML(200, "<DescribeFlowLogsResponse><flowLogSet>"+logs.String()+"</flowLogSet></DescribeFlowLogsResponse>")
	})
	cfg, err := s.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	g, skips := &vpcNetworkGenerator{}, &importreport.Skips{}
	g.CollectSkips(skips)
	if err := g.ParseFilters([]string{"Type=flow_log;Name=name;Value=any"}); err != nil {
		t.Fatal(err)
	}
	if err := g.discover((*ec2SDKReader)(ec2.NewFromConfig(cfg)), networkTestAccount, cfg.Region); err != nil {
		t.Fatal(err)
	}
	if got := awsResourceIDs(g.Resources, "aws_flow_log"); !slices.Equal(got, []string{"fl-vpc-one"}) {
		t.Errorf("found %v", got)
	}
	want := []importreport.Skip{
		{Reason: importreport.ReasonNotReady, Type: "aws_flow_log", Objects: 1},
		{Reason: importreport.ReasonOwnership, Type: "aws_flow_log", Objects: 1},
		{Reason: importreport.ReasonUnsupported, Type: "aws_flow_log", Objects: 3},
	}
	if got := skips.All(); !slices.Equal(got, want) {
		t.Errorf("counted %v, want %v", got, want)
	}
}

// IPAM writes the entries, but the user made the list and can want it.
func TestNetworkPrefixListSkipReasons(t *testing.T) {
	s := discoveryService(func(*http.Request) (*http.Response, error) {
		list := func(id, owner, state, more string) string {
			return "<item><prefixListId>" + id + "</prefixListId><ownerId>" + owner + "</ownerId><state>" + state + "</state>" + more + "</item>"
		}
		return discoveryXML(200, "<DescribeManagedPrefixListsResponse><prefixListSet>"+
			list("pl-ok", networkTestAccount, "create-complete", "")+
			list("pl-ipam", networkTestAccount, "create-complete", "<ipamPrefixListResolverTargetId>target</ipamPrefixListResolverTargetId>")+
			list("pl-new", networkTestAccount, "create-in-progress", "")+
			list("pl-foreign", "210987654321", "create-complete", "")+"</prefixListSet></DescribeManagedPrefixListsResponse>")
	})
	cfg, err := s.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	g, skips := &vpcNetworkGenerator{}, &importreport.Skips{}
	g.CollectSkips(skips)
	if err := g.ParseFilters([]string{"Type=ec2_managed_prefix_list;Name=name;Value=any"}); err != nil {
		t.Fatal(err)
	}
	if err := g.discover((*ec2SDKReader)(ec2.NewFromConfig(cfg)), networkTestAccount, cfg.Region); err != nil {
		t.Fatal(err)
	}
	if got := awsResourceIDs(g.Resources, prefixKind); !slices.Equal(got, []string{"pl-ok"}) {
		t.Errorf("found %v", got)
	}
	want := []importreport.Skip{
		{Reason: importreport.ReasonNotReady, Type: prefixKind, Objects: 1},
		{Reason: importreport.ReasonOwnership, Type: prefixKind, Objects: 1},
		{Reason: importreport.ReasonUnsupported, Type: prefixKind, Objects: 1},
	}
	if got := skips.All(); !slices.Equal(got, want) {
		t.Errorf("counted %v, want %v", got, want)
	}
}

// EC2 does not label the default set, but each Region has one. A single set with
// its values must be it. Two of them are undecided.
func TestNetworkDefaultDHCPSets(t *testing.T) {
	amazon := dhcpOption("domain-name-servers", "AmazonProvidedDNS")
	standard := dhcpOption("domain-name", "ec2.internal") + amazon
	set := func(id, options string) string { return dhcpSet(id, networkTestAccount, options, "") }
	foreign := dhcpSet("dopt-foreign", "210987654321", standard, "")
	for _, tc := range []struct {
		name, sets, filter string
		want               []importreport.Skip
	}{
		{"ordinary account", set("dopt-default", standard) + set("dopt-corp", dhcpOption("domain-name", "corp.example")) + foreign, "Type=vpc_dhcp_options;Name=tags.a;Value=b",
			[]importreport.Skip{{Reason: importreport.ReasonOwnership, Type: dhcpKind, Objects: 1}, {Reason: importreport.ReasonProviderManaged, Type: dhcpKind, Objects: 1}}},
		{"two sets", set("dopt-default", standard) + set("dopt-copy", standard), "Type=vpc_dhcp_options;Name=tags.a;Value=b",
			[]importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: dhcpKind, Objects: 2}}},
		{"other values", set("dopt-default", standard) + set("dopt-plain", amazon), "Type=vpc_dhcp_options;Name=tags.a;Value=b",
			[]importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: dhcpKind, Objects: 1}, {Reason: importreport.ReasonProviderManaged, Type: dhcpKind, Objects: 1}}},
		{"unknown option", set("dopt-new", standard+dhcpOption("new-option", "1")), "Type=vpc_dhcp_options;Name=tags.a;Value=b",
			[]importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: dhcpKind, Objects: 1}}},
		{"selected", set("dopt-default", standard), "vpc_dhcp_options=dopt-default",
			[]importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: dhcpKind, Objects: 1, Requested: true}}},
	} {
		s := discoveryService(func(*http.Request) (*http.Response, error) {
			return discoveryXML(200, "<DescribeDhcpOptionsResponse><dhcpOptionsSet>"+tc.sets+"</dhcpOptionsSet></DescribeDhcpOptionsResponse>")
		})
		cfg, err := s.generateConfig()
		if err != nil {
			t.Fatal(err)
		}
		g, skips := &vpcNetworkGenerator{}, &importreport.Skips{}
		g.SetProviderName("aws")
		g.CollectSkips(skips)
		if err := g.ParseFilters([]string{tc.filter}); err != nil {
			t.Fatal(err)
		}
		if err := g.discover((*ec2SDKReader)(ec2.NewFromConfig(cfg)), networkTestAccount, cfg.Region); err != nil {
			t.Fatal(err)
		}
		if got := skips.All(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: counted %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNetworkDHCPAssociationScope(t *testing.T) {
	s := discoveryService(func(req *http.Request) (*http.Response, error) {
		if err := req.ParseForm(); err != nil {
			return nil, err
		}
		switch action := req.Form.Get("Action"); action {
		case "DescribeVpcs":
			if req.Form.Get("VpcId.1") != "vpc-one" {
				t.Errorf("unscoped VPC read: %v", req.Form)
			}
			return discoveryXML(200, `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-one</vpcId><ownerId>123456789012</ownerId><state>available</state><dhcpOptionsId>dopt-custom</dhcpOptionsId></item></vpcSet></DescribeVpcsResponse>`)
		case "DescribeDhcpOptions":
			if req.Form.Get("DhcpOptionsId.1") != "dopt-custom" {
				t.Errorf("unscoped DHCP read: %v", req.Form)
			}
			return discoveryXML(200, `<DescribeDhcpOptionsResponse><dhcpOptionsSet><item><dhcpOptionsId>dopt-custom</dhcpOptionsId><ownerId>123456789012</ownerId><dhcpConfigurationSet><item><key>domain-name</key><valueSet><item><value>corp.example</value></item></valueSet></item></dhcpConfigurationSet></item></dhcpOptionsSet></DescribeDhcpOptionsResponse>`)
		default:
			t.Errorf("unexpected sibling %s", action)
			return discoveryXML(403, "")
		}
	})
	cfg, err := s.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	g := &vpcNetworkGenerator{}
	if err := g.ParseFilters([]string{"aws_vpc_dhcp_options_association=dopt-custom-vpc-one"}); err != nil {
		t.Fatal(err)
	}
	if err := g.discover((*ec2SDKReader)(ec2.NewFromConfig(cfg)), networkTestAccount, cfg.Region); err != nil {
		t.Fatal(err)
	}
	if got := awsResourceIDs(g.Resources, "aws_vpc_dhcp_options_association"); len(g.Resources) != 1 || !slices.Equal(got, []string{"dopt-custom-vpc-one"}) {
		t.Fatalf("associations: %v, resources: %v", got, g.Resources)
	}
}

func TestNetworkFlowLogTokenCycle(t *testing.T) {
	s := discoveryService(func(req *http.Request) (*http.Response, error) {
		if req.FormValue("Action") == "DescribeVpcs" {
			return discoveryXML(200, `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-one</vpcId><ownerId>123456789012</ownerId><state>available</state></item></vpcSet></DescribeVpcsResponse>`)
		}
		if req.FormValue("Action") != "DescribeFlowLogs" || req.FormValue("FlowLogId.1") != "fl-one" {
			t.Errorf("unexpected request: %v", req.Form)
		}
		return discoveryXML(200, `<DescribeFlowLogsResponse><nextToken>repeated</nextToken></DescribeFlowLogsResponse>`)
	})
	cfg, err := s.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	g := &vpcNetworkGenerator{}
	if err := g.ParseFilters([]string{"flow_log=fl-one"}); err != nil {
		t.Fatal(err)
	}
	err = g.discover((*ec2SDKReader)(ec2.NewFromConfig(cfg)), networkTestAccount, cfg.Region)
	if err == nil || !strings.Contains(err.Error(), "DescribeFlowLogs: repeated") {
		t.Fatalf("cycle: %v", err)
	}
}

func TestRAMRelationshipScope(t *testing.T) {
	const share = "arn:aws:ram:us-east-1:123456789012:resource-share/one"
	g := &ramGenerator{}
	if err := g.ParseFilters([]string{"Type=aws_ram_resource_association;Name=resource_share_arn;Value='" + share + "'"}); err != nil {
		t.Fatal(err)
	}
	if scope := g.scope(ramResource); len(scope) != 1 || !scope[share] {
		t.Fatalf("share scope: %v", scope)
	}
	for _, kind := range []string{ramShare, ramPrincipal} {
		if scope := g.scope(kind); scope == nil || len(scope) > 0 {
			t.Fatalf("selected sibling %s: %v", kind, scope)
		}
	}
	for entity, want := range map[string]bool{
		"123456789012":      false,
		"210987654321":      true,
		"ram.amazonaws.com": false,
		"arn:aws:organizations::123456789012:ou/o-org/ou-example": true,
		"arn:aws:iam::123456789012:role/team,one":                 false,
	} {
		if got := safeRAMEntity(types.ResourceShareAssociationTypePrincipal, entity, networkTestAccount); got != want {
			t.Errorf("principal %q accepted: %t", entity, got)
		}
	}
}
