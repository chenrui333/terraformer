// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	"github.com/chenrui333/terraformer/terraformutils"
)

func wafSummary(name string) map[string]any {
	return map[string]any{"Name": name, "Id": name + "-0123456789", "ARN": "arn:aws:wafv2:us-east-1:123456789012:" + name}
}

func TestWafv2DiscoveryFollowsMarkersAndSkipsFirewallManager(t *testing.T) {
	const alb = "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/web/1"
	config := awsJSONConfig(t, func(operation string, request map[string]any) (any, string) {
		fields := map[string]string{"ListWebACLs": "WebACLs", "ListIPSets": "IPSets",
			"ListRegexPatternSets": "RegexPatternSets", "ListRuleGroups": "RuleGroups"}
		if field := fields[operation]; field != "" {
			if request["NextMarker"] == nil {
				return map[string]any{field: []any{wafSummary("first")}, "NextMarker": "more"}, ""
			}
			return map[string]any{field: []any{wafSummary("second")}}, ""
		}
		switch operation {
		case "GetWebACL":
			return map[string]any{"WebACL": map[string]any{"ManagedByFirewallManager": request["Name"] == "first"}}, ""
		case "ListResourcesForWebACL":
			switch request["ResourceType"] {
			case "APPLICATION_LOAD_BALANCER":
				return map[string]any{"ResourceArns": []string{alb}}, ""
			case "APP_RUNNER_SERVICE":
				return map[string]any{"__type": "WAFInvalidParameterException", "Field": "RESOURCE_TYPE"}, "WAFInvalidParameterException"
			case "AMPLIFY", "AMPLIFY_GEN_3":
				t.Errorf("regional web ACL queried for %s", request["ResourceType"])
			}
			return map[string]any{}, ""
		case "ListLoggingConfigurations":
			return map[string]any{"LoggingConfigurations": []any{
				map[string]any{"ResourceArn": "central", "ManagedByFirewallManager": true},
				map[string]any{"ResourceArn": "owned"},
			}}, ""
		}
		return nil, "UnexpectedOperation"
	})
	g := NewWafv2RegionalGenerator()
	if err := g.loadWAF(wafv2.NewFromConfig(config)); err != nil {
		t.Fatal(err)
	}
	both := []string{"first-0123456789", "second-0123456789"}
	for kind, want := range map[string][]string{
		"aws_wafv2_web_acl":                       both[1:],
		"aws_wafv2_ip_set":                        both,
		"aws_wafv2_regex_pattern_set":             both,
		"aws_wafv2_rule_group":                    both,
		"aws_wafv2_web_acl_logging_configuration": {"owned"},
		// The provider reads associations by the pair of ARNs.
		"aws_wafv2_web_acl_association": {"arn:aws:wafv2:us-east-1:123456789012:second," + alb},
	} {
		if got := awsResourceIDs(g.Resources, kind); !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", kind, got, want)
		}
	}
}

func TestWafv2DiscoveryRejectsRepeatedMarker(t *testing.T) {
	config := awsJSONConfig(t, func(string, map[string]any) (any, string) {
		return map[string]any{"NextMarker": "same"}, ""
	})
	err := NewWafv2RegionalGenerator().loadWAF(wafv2.NewFromConfig(config))
	if err == nil || !strings.Contains(err.Error(), "repeated continuation token") {
		t.Fatalf("loadWAF() error = %v", err)
	}
}

func TestWafv2ConversionKeepsEmptyBlocksAndLiterals(t *testing.T) {
	g := NewWafv2RegionalGenerator()
	r := terraformutils.NewSimpleResource("id", "acl", "aws_wafv2_web_acl", "aws", nil)
	r.Item = map[string]any{"name": "acl"}
	r.InstanceState.TypedAttributes = json.RawMessage(`{"name":"acl","token_domains":["example.test"],
		"default_action":[{"allow":[{"custom_request_handling":[]}],"block":[]}],
		"rule":[{"name":"log4j","priority":0,"override_action":[{"none":[{}],"count":[]}],
		"statement":[{"byte_match_statement":[{"search_string":"${jndi:","field_to_match":[{"uri_path":[{}],"body":[]}]}]}]}]}`)
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	empty := []any{map[string]any{}}
	want := map[string]any{
		"name":           "acl",
		"default_action": []any{map[string]any{"allow": empty}},
		"rule": []any{map[string]any{
			"name": "log4j", "priority": json.Number("0"), "override_action": []any{map[string]any{"none": empty}},
			"statement": []any{map[string]any{"byte_match_statement": []any{map[string]any{
				"search_string": "$${jndi:", "field_to_match": []any{map[string]any{"uri_path": empty}},
			}}}},
		}},
	}
	if got := g.Resources[0].Item; !reflect.DeepEqual(got, want) {
		t.Fatalf("Item = %#v, want %#v", got, want)
	}
}
