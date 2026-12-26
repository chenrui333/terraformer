// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"
	"net/http"
	"testing"
)

func TestSESReceiptRulesShareNames(t *testing.T) {
	for _, filter := range []string{"ses_receipt_rule=store", "Type=ses_receipt_rule;Name=name;Value=store"} {
		g := SesGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
			action, fields := queryAction(t, r)
			body := ""
			switch action {
			case "ListReceiptRuleSets":
				body = "<RuleSets><member><Name>blue</Name></member><member><Name>green</Name></member></RuleSets>"
			case "DescribeReceiptRuleSet":
				body = "<Rules><member><Name>store</Name></member><member><Name>only-" + fields.Get("RuleSetName") + "</Name></member></Rules>"
			}
			return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", action, body))
		})}
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		g.InitialCleanup()
		g.PostRefreshCleanup()
		var got []string
		for _, r := range g.Resources {
			if r.InstanceInfo.Type == "aws_ses_receipt_rule" {
				got = append(got, r.InstanceState.Attributes["rule_set_name"]+"/"+r.InstanceState.ID)
			}
		}
		if fmt.Sprint(got) != "[blue/store green/store]" {
			t.Errorf("%s: rules = %q, want the rule of both sets", filter, got)
		}
	}
}
