// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ram/types"
)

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
	if scope := g.scope("ram_resource_association"); len(scope) != 1 || !scope[share] {
		t.Fatalf("share scope: %v", scope)
	}
	for _, kind := range []string{ramShare, "ram_principal_association"} {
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
