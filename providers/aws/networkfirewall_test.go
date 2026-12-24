// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestNetworkFirewallManagerExactARN(t *testing.T) {
	const prefix = "arn:aws:network-firewall:us-east-1:123456789012:"
	for kind, id := range map[string]string{
		nfwFirewall: prefix + "firewall/FMManagedNetworkFirewall-edge",
		nfwPolicy:   prefix + "firewall-policy/FMManagedNetworkFirewallPolicy-edge",
	} {
		g := NetworkFirewallGenerator{AWSService: discoveryAnswers(func(operation, _ string) (int, string) {
			t.Fatalf("attempt to read managed resource: %s", operation)
			return 0, ""
		})}
		if err := g.ParseFilters([]string{kind + "='" + id + "'"}); err != nil {
			t.Fatal(err)
		}
		if err := g.InitResources(); err == nil || !strings.Contains(err.Error(), id) || len(g.Resources) != 0 {
			t.Errorf("expected refusal for %s, got %v, %v", id, g.Resources, err)
		}
	}
}

func TestNetworkFirewallFilteredOwnership(t *testing.T) {
	const prefix = "arn:aws:network-firewall:us-east-1:123456789012:"
	denied := errors.New("denied rule group")
	for _, tc := range []struct {
		arn  string
		read bool
	}{
		{prefix + "stateful-rulegroup/web", true},
		{prefix + "stateless-rulegroup/web", true},
		{prefix + "firewall/web", false},
		{"arn:aws:network-firewall:us-east-1:aws-managed:stateful-rulegroup/web", false},
		{"arn:aws:network-firewall:us-east-1:210987654321:stateful-rulegroup/web", false},
		{"arn:aws:network-firewall:us-west-2:123456789012:stateful-rulegroup/web", false},
	} {
		t.Run(tc.arn, func(t *testing.T) {
			g := NetworkFirewallGenerator{AWSService: discoveryService(func(req *http.Request) (*http.Response, error) {
				if strings.HasPrefix(req.URL.Host, "sts.") {
					return discoveryXML(200, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
				}
				if !tc.read || req.URL.Path != "/service/NetworkFirewall_20201112/operation/DescribeRuleGroup" {
					t.Fatalf("unexpected discovery call: %s", req.URL)
				}
				return nil, denied
			})}
			if err := g.ParseFilters([]string{"aws_networkfirewall_rule_group='" + tc.arn + "'"}); err != nil {
				t.Fatal(err)
			}
			err := g.InitResources()
			if (tc.read && !errors.Is(err, denied)) || (!tc.read && err != nil) || len(g.Resources) != 0 {
				t.Fatalf("resources = %v, error = %v", g.Resources, err)
			}
		})
	}
}
