// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const standaloneGroups = `<DescribeSecurityGroupsResponse><securityGroupInfo>
<item><groupId>sg-1</groupId><groupName>web</groupName><ownerId>123456789012</ownerId><vpcId>vpc-1</vpcId>
	<ipPermissions><item><ipProtocol>tcp</ipProtocol><fromPort>443</fromPort><toPort>443</toPort><ipRanges><item><cidrIp>10.0.0.0/8</cidrIp></item></ipRanges></item></ipPermissions></item>
<item><groupId>sg-2</groupId><groupName>default</groupName><ownerId>123456789012</ownerId><vpcId>vpc-1</vpcId></item>
<item><groupId>sg-foreign</groupId><groupName>shared</groupName><ownerId>222222222222</ownerId><vpcId>vpc-1</vpcId></item>
</securityGroupInfo></DescribeSecurityGroupsResponse>`

func standaloneRule(id, group, egress, protocol, port string) string {
	return "<item><securityGroupRuleId>" + id + "</securityGroupRuleId><groupId>" + group + "</groupId><groupOwnerId>123456789012</groupOwnerId>" + egress +
		"<ipProtocol>" + protocol + "</ipProtocol><fromPort>" + port + "</fromPort><toPort>" + port + "</toPort></item>"
}

func standaloneScan(t *testing.T, skips *importreport.Skips, pages ...string) (*SecurityGenerator, error) {
	t.Helper()
	calls := 0
	g := &SecurityGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		action, _ := queryAction(t, r)
		if action == "DescribeSecurityGroups" {
			return discoveryXML(200, standaloneGroups)
		}
		if action != "DescribeSecurityGroupRules" || calls == len(pages) {
			t.Fatalf("unexpected %s", action)
		}
		calls++
		if pages[calls-1] == "denied" {
			return discoveryXML(403, "<Response><Errors><Error><Code>UnauthorizedOperation</Code></Error></Errors></Response>")
		}
		next := ""
		if calls < len(pages) {
			next = "<nextToken>more</nextToken>"
		}
		return discoveryXML(200, "<DescribeSecurityGroupRulesResponse><securityGroupRuleSet>"+pages[calls-1]+"</securityGroupRuleSet>"+next+"</DescribeSecurityGroupRulesResponse>")
	})}
	g.CollectSkips(skips)
	return g, g.InitResources()
}

func TestStandaloneGroupRules(t *testing.T) {
	const in, out = "<isEgress>false</isEgress>", "<isEgress>true</isEgress>"
	t.Setenv("SPLIT_SG_RULES", "standalone")
	skips := &importreport.Skips{}
	g, err := standaloneScan(t, skips,
		standaloneRule("sgr-1", "sg-1", in, "tcp", "443")+standaloneRule("sgr-2", "sg-2", in, "-1", "-1"),
		standaloneRule("sgr-3", "sg-1", out, "-1", "-1")+standaloneRule("sgr-4", "sg-1", in, "icmp", "-1")+standaloneRule("sgr-5", "sg-foreign", in, "tcp", "22")+standaloneRule("sgr-6", "sg-new", out, "tcp", "22"))
	if err != nil {
		t.Fatal(err)
	}
	// The default group and other accounts' groups stay out with their rules. A rule
	// of a group that the first list did not return shows a gap.
	if got, want := skips.All(), []importreport.Skip{
		{Reason: importreport.ReasonIncompleteDiscovery, Type: "aws_vpc_security_group_egress_rule", Objects: 1},
		{Reason: importreport.ReasonOwnership, Type: "aws_security_group", Objects: 1},
		{Reason: importreport.ReasonOwnership, Type: "aws_vpc_security_group_ingress_rule", Objects: 1},
		{Reason: importreport.ReasonProviderManaged, Type: "aws_security_group", Objects: 1},
		{Reason: importreport.ReasonProviderManaged, Type: "aws_vpc_security_group_ingress_rule", Objects: 1},
	}; !slices.Equal(got, want) {
		t.Errorf("counted %v, want %v", got, want)
	}
	want := map[string]string{"sg-1": "aws_security_group", "sgr-1": "aws_vpc_security_group_ingress_rule", "sgr-3": "aws_vpc_security_group_egress_rule", "sgr-4": "aws_vpc_security_group_ingress_rule"}
	if len(g.Resources) != len(want) {
		t.Fatalf("resources = %+v", g.Resources)
	}
	for _, r := range g.Resources {
		id, attributes := r.InstanceState.ID, r.InstanceState.Attributes
		if r.InstanceInfo.Type != want[id] {
			t.Errorf("%s: type %s", id, r.InstanceInfo.Type)
		}
		if id == "sg-1" {
			if r.AdditionalFields["clearRules"] != true {
				t.Error("the group keeps inline rules next to standalone ones")
			}
			continue
		}
		// Ports of a rule for all protocols must stay unset.
		port, set := attributes["from_port"]
		if attributes["security_group_id"] != "sg-1" || set != (id == "sgr-4") || set && port != "-1" {
			t.Errorf("%s: %v", id, attributes)
		}
	}
	for name, page := range map[string]string{"denied": "denied", "direction": standaloneRule("sgr-1", "sg-1", "", "tcp", "443"), "rule ID": standaloneRule("", "sg-1", in, "tcp", "443")} {
		if _, err := standaloneScan(t, &importreport.Skips{}, page); err == nil {
			t.Errorf("%s: hid an incomplete rule list", name)
		}
	}
}

// Changing the form changes the import scope, so one form cannot silently
// replace the output of another.
func TestGroupRuleModes(t *testing.T) {
	disableSplitSecurityGroupRules(t)
	if groupRuleMode() != groupRulesInline {
		t.Error("rules are not inline by default")
	}
	for value, want := range map[string]string{"": groupRulesSplit, "1": groupRulesSplit, "true": groupRulesSplit, "standalone": groupRulesStandalone} {
		t.Setenv("SPLIT_SG_RULES", value)
		if got := groupRuleMode(); got != want {
			t.Errorf("%q: mode %q, want %q", value, got, want)
		}
	}
}
