// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	resolverARN   = "arn:aws:route53resolver:us-east-1:123456789012:"
	resolverIn    = "rslvr-in-0123456789abcdef0"
	resolverRule  = "rslvr-rr-0123456789abcdef0"
	resolverLog   = "rqlc-0123456789abcdef"
	resolverGroup = "rslvr-frg-0123456789abcdef"
	resolverDeny  = `{"__type":"AccessDeniedException","message":"private-response"}`
)

var resolverLists = map[string]struct{ op, list string }{
	"aws_route53_resolver_endpoint":                        {"ListResolverEndpoints", "ResolverEndpoints"},
	"aws_route53_resolver_rule":                            {"ListResolverRules", "ResolverRules"},
	"aws_route53_resolver_rule_association":                {"ListResolverRuleAssociations", "ResolverRuleAssociations"},
	"aws_route53_resolver_query_log_config":                {"ListResolverQueryLogConfigs", "ResolverQueryLogConfigs"},
	"aws_route53_resolver_query_log_config_association":    {"ListResolverQueryLogConfigAssociations", "ResolverQueryLogConfigAssociations"},
	"aws_route53_resolver_firewall_rule_group":             {"ListFirewallRuleGroups", "FirewallRuleGroups"},
	"aws_route53_resolver_firewall_rule_group_association": {"ListFirewallRuleGroupAssociations", "FirewallRuleGroupAssociations"},
}

func resolverScan(t *testing.T, kind string, rows ...string) inventory.Collection {
	t.Helper()
	l := resolverLists[kind]
	return dataScan(t, kind, func(r *http.Request) (*http.Response, error) {
		if op := arnLastSegment(r.Header.Get("X-Amz-Target"), "."); op != l.op {
			t.Fatalf("unexpected read %s", op)
		}
		return sqsDiscoveryResponse(200, `{"`+l.list+`":[`+strings.Join(rows, ",")+`]}`)
	})
}

func TestInventoryResolverFields(t *testing.T) {
	const none = inventory.NotSet
	type fields = map[string]string
	for _, tc := range []struct {
		kind, identity string
		rows           []fieldRow
	}{
		{"aws_route53_resolver_endpoint", `"Id":"` + resolverIn + `","Arn":"` + resolverARN + `resolver-endpoint/` + resolverIn + `","StatusMessage":"private-response"`, []fieldRow{
			{`,"Status":"OPERATIONAL","Direction":"INBOUND","ResolverEndpointType":"IPV4","Protocols":["DoH","Do53"],"IpAddressCount":2,"RniEnhancedMetricsEnabled":true,"TargetNameServerMetricsEnabled":true`,
				fields{"status": "OPERATIONAL", "direction": "INBOUND", "resolver_endpoint_type": "IPV4", "protocols": "Do53,DoH", "ip_address_count": "2", "rni_enhanced_metrics_enabled": "true", "target_name_server_metrics_enabled": "true"}},
			{`,"Status":"UPDATING","Direction":"OUTBOUND","ResolverEndpointType":"DUALSTACK","Protocols":["Do53"],"IpAddressCount":3,"RniEnhancedMetricsEnabled":false,"TargetNameServerMetricsEnabled":false`,
				fields{"status": "UPDATING", "direction": "OUTBOUND", "resolver_endpoint_type": "DUALSTACK", "protocols": "Do53", "ip_address_count": "3", "rni_enhanced_metrics_enabled": "false", "target_name_server_metrics_enabled": "false"}},
			{"", fields{"status": "", "direction": "", "resolver_endpoint_type": "", "protocols": "", "ip_address_count": "", "rni_enhanced_metrics_enabled": "", "target_name_server_metrics_enabled": ""}},
		}},
		{"aws_route53_resolver_rule", `"Id":"` + resolverRule + `","OwnerId":"123456789012","StatusMessage":"private-response"`, []fieldRow{
			{`,"Status":"COMPLETE","RuleType":"FORWARD","DomainName":"corp.example.","ShareStatus":"NOT_SHARED","TargetIps":[{"Ip":"private-response"},{"Ip":"private-response"}]`,
				fields{"status": "COMPLETE", "rule_type": "FORWARD", "domain_name": "corp.example.", "share_status": "NOT_SHARED", "target_count": "2"}},
			{`,"Status":"FAILED","RuleType":"SYSTEM","DomainName":"lab.example.","ShareStatus":"SHARED_BY_ME"`,
				fields{"status": "FAILED", "rule_type": "SYSTEM", "domain_name": "lab.example.", "share_status": "SHARED_BY_ME", "target_count": none}},
			{"", fields{"status": "", "rule_type": "", "domain_name": "", "share_status": "", "target_count": ""}},
			{`,"RuleType":"FORWARD"`, fields{"target_count": ""}},
		}},
		{"aws_route53_resolver_rule_association", `"Id":"rslvr-rrassoc-0123456789abcdef0","ResolverRuleId":"` + resolverRule + `","VPCId":"vpc-12345678"`, []fieldRow{
			{`,"Status":"COMPLETE"`, fields{"status": "COMPLETE"}},
			{`,"Status":"FAILED"`, fields{"status": "FAILED"}},
			{"", fields{"status": ""}},
		}},
		{"aws_route53_resolver_query_log_config", `"Id":"` + resolverLog + `","OwnerId":"123456789012"`, []fieldRow{
			{`,"Status":"CREATED","ShareStatus":"NOT_SHARED","DestinationArn":"arn:aws:logs:us-east-1:123456789012:log-group:/dns/queries:*"`, fields{"status": "CREATED", "share_status": "NOT_SHARED", "destination_service": "logs"}},
			{`,"Status":"FAILED","ShareStatus":"SHARED_BY_ME","DestinationArn":"arn:aws:s3:::dns-queries/private-response"`, fields{"status": "FAILED", "share_status": "SHARED_BY_ME", "destination_service": "s3"}},
			{`,"DestinationArn":"arn:aws:firehose:us-east-1:123456789012:deliverystream/private-response"`, fields{"status": "", "share_status": "", "destination_service": "firehose"}},
		}},
		{"aws_route53_resolver_query_log_config_association", `"Id":"rqlca-0123456789abcdef","ErrorMessage":"private-response"`, []fieldRow{
			{`,"Status":"ACTIVE"`, fields{"status": "ACTIVE"}},
			{`,"Status":"ACTION_NEEDED"`, fields{"status": "ACTION_NEEDED"}},
			{"", fields{"status": ""}},
		}},
		{"aws_route53_resolver_firewall_rule_group_association", `"Id":"rslvr-frgassoc-0123456789abcdef","Arn":"` + resolverARN + `firewall-rule-group-association/rslvr-frgassoc-0123456789abcdef"`, []fieldRow{
			{`,"Status":"COMPLETE","Priority":101,"MutationProtection":"ENABLED"`, fields{"status": "COMPLETE", "priority": "101", "mutation_protection": "ENABLED"}},
			{`,"Status":"UPDATING","Priority":200,"MutationProtection":"DISABLED"`, fields{"status": "UPDATING", "priority": "200", "mutation_protection": "DISABLED"}},
			{"", fields{"status": "", "priority": "", "mutation_protection": ""}},
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			checkFieldRows(t, tc.kind, tc.rows, func(body string) inventory.Collection { return resolverScan(t, tc.kind, "{"+tc.identity+body+"}") })
		})
	}
	t.Run("aws_route53_resolver_firewall_rule_group", func(t *testing.T) {
		row := func(share, detail string) inventory.Collection {
			return dataScan(t, "aws_route53_resolver_firewall_rule_group", func(r *http.Request) (*http.Response, error) {
				return inventoryResponse(t, map[string]string{
					"ListFirewallRuleGroups": `{"FirewallRuleGroups":[{"Id":"` + resolverGroup + `","OwnerId":"123456789012","ShareStatus":"` + share + `"}]}`,
					"GetFirewallRuleGroup":   `{"FirewallRuleGroup":{"Id":"` + resolverGroup + `","StatusMessage":"private-response",` + detail + `}}`,
				}, r)
			})
		}
		checkFieldRows(t, "aws_route53_resolver_firewall_rule_group", []fieldRow{
			{`NOT_SHARED|"Status":"COMPLETE","RuleCount":4`, fields{"share_status": "NOT_SHARED", "status": "COMPLETE", "rule_count": "4"}},
			{`SHARED_BY_ME|"Status":"UPDATING","RuleCount":0`, fields{"share_status": "SHARED_BY_ME", "status": "UPDATING", "rule_count": "0"}},
			{`|"Status":"COMPLETE"`, fields{"share_status": "", "rule_count": ""}},
		}, func(body string) inventory.Collection {
			share, detail, _ := strings.Cut(body, "|")
			return row(share, detail)
		})
	})
}

func TestInventoryResolverOwnershipAndLinks(t *testing.T) {
	inferred := func(relation, kind, id string) inventory.Link {
		return inventory.Link{Relation: relation, Type: kind, ID: id, Inferred: true}
	}
	const endpoint = `"Status":"OPERATIONAL","SecurityGroupIds":["sg-12345678"],"HostVPCId":"vpc-12345678"`
	for _, tc := range []struct {
		kind string
		rows []string
		want map[string]string // ownership and evidence
		link inventory.Link    // of the first row
	}{
		{"aws_route53_resolver_endpoint", []string{
			`{"Id":"` + resolverIn + `","Arn":"` + resolverARN + `resolver-endpoint/` + resolverIn + `",` + endpoint + `}`,
			`{"Id":"rslvr-out-0123456789abcdef0","Arn":"` + resolverARN + `resolver-endpoint/rslvr-out-0123456789abcdef0","Status":"DELETING"}`,
			`{"Id":"rslvr-out-0123456789abcdef1","Status":"OPERATIONAL"}`,
		}, map[string]string{resolverIn: "account caller-account", "rslvr-out-0123456789abcdef0": "unknown not-active", "rslvr-out-0123456789abcdef1": "unknown owner-unverified"},
			inferred("security-group", "aws_security_group", "sg-12345678")},
		{"aws_route53_resolver_rule", []string{
			`{"Id":"` + resolverRule + `","OwnerId":"123456789012","Status":"COMPLETE","ShareStatus":"NOT_SHARED","RuleType":"FORWARD","ResolverEndpointId":"` + resolverIn + `"}`,
			// AWS documents the owner as the account a rule is shared with.
			`{"Id":"rslvr-rr-0123456789abcdef2","OwnerId":"123456789012","Status":"COMPLETE","ShareStatus":"SHARED_WITH_ME"}`,
			`{"Id":"rslvr-rr-0123456789abcdef3","OwnerId":"222222222222","Status":"COMPLETE","ShareStatus":"SHARED_BY_ME"}`,
			`{"Id":"rslvr-rr-0123456789abcdef4","OwnerId":"123456789012","Status":"COMPLETE"}`,
			`{"Id":"rslvr-rr-0123456789abcdef1","OwnerId":"222222222222","Status":"COMPLETE","ShareStatus":"SHARED_WITH_ME"}`,
			`{"Id":"rslvr-autodefined-rr-internet-resolver","OwnerId":"Route 53 Resolver","Status":"COMPLETE","RuleType":"RECURSIVE"}`,
		}, map[string]string{resolverRule: "account caller-account", "rslvr-rr-0123456789abcdef1": "external foreign-account", "rslvr-autodefined-rr-internet-resolver": "external provider-managed",
			"rslvr-rr-0123456789abcdef2": "external shared-with-caller", "rslvr-rr-0123456789abcdef3": "account caller-account", "rslvr-rr-0123456789abcdef4": "unknown owner-unverified"},
			inventory.Link{Relation: "endpoint", Type: "aws_route53_resolver_endpoint", ID: resolverIn, Account: "123456789012"}},
		{"aws_route53_resolver_rule_association", []string{
			`{"Id":"rslvr-rrassoc-0123456789abcdef0","ResolverRuleId":"` + resolverRule + `","VPCId":"vpc-12345678","Status":"COMPLETE"}`,
			`{"Id":"rslvr-autodefined-assoc-vpc-12345678-internet-resolver","ResolverRuleId":"rslvr-autodefined-rr-internet-resolver","VPCId":"vpc-12345678","Status":"COMPLETE"}`,
		}, map[string]string{"rslvr-rrassoc-0123456789abcdef0": "unknown owner-unverified", "rslvr-autodefined-assoc-vpc-12345678-internet-resolver": "external provider-managed"},
			inferred("rule", "aws_route53_resolver_rule", resolverRule)},
		{"aws_route53_resolver_query_log_config", []string{
			`{"Id":"` + resolverLog + `","OwnerId":"123456789012","Status":"CREATED","DestinationArn":"arn:aws:logs:us-east-1:123456789012:log-group:/dns/queries"}`,
			`{"Id":"rqlc-0123456789abcdee","OwnerId":"222222222222","Status":"CREATED","DestinationArn":"arn:aws:s3:::queries"}`,
		}, map[string]string{resolverLog: "account caller-account", "rqlc-0123456789abcdee": "external foreign-account"},
			inventory.Link{Relation: "destination", Type: "aws_cloudwatch_log_group", ID: "/dns/queries", Account: "123456789012", Region: "us-east-1"}},
		{"aws_route53_resolver_query_log_config_association", []string{
			`{"Id":"rqlca-0123456789abcdef","ResolverQueryLogConfigId":"` + resolverLog + `","ResourceId":"vpc-12345678","Status":"ACTIVE"}`,
		}, map[string]string{"rqlca-0123456789abcdef": "unknown owner-unverified"}, inferred("query-log-config", "aws_route53_resolver_query_log_config", resolverLog)},
		{"aws_route53_resolver_firewall_rule_group_association", []string{
			`{"Id":"rslvr-frgassoc-0123456789abcdef","Arn":"` + resolverARN + `firewall-rule-group-association/rslvr-frgassoc-0123456789abcdef","FirewallRuleGroupId":"` + resolverGroup + `","VpcId":"vpc-12345678","Status":"COMPLETE"}`,
			`{"Id":"rslvr-frgassoc-0123456789abcdee","Arn":"` + resolverARN + `firewall-rule-group-association/rslvr-frgassoc-0123456789abcdee","ManagedOwnerName":"Firewall Manager","Status":"COMPLETE"}`,
		}, map[string]string{"rslvr-frgassoc-0123456789abcdef": "account caller-account", "rslvr-frgassoc-0123456789abcdee": "external provider-managed"},
			inferred("rule-group", "aws_route53_resolver_firewall_rule_group", resolverGroup)},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := resolverScan(t, tc.kind, tc.rows...)
			if c.Status != inventory.Complete || len(c.Resources) != len(tc.want) {
				t.Fatal(c)
			}
			for id, want := range tc.want {
				r := groupRow(t, c, id)
				if got := r.Ownership + " " + strings.Join(r.Evidence, ","); got != want || (r.OwnerAccount != "") != strings.HasSuffix(want, "foreign-account") {
					t.Errorf("%s: want %s, got %s", id, want, got)
				}
			}
			first, _, _ := strings.Cut(strings.TrimPrefix(tc.rows[0], `{"Id":"`), `"`)
			if r := groupRow(t, c, first); !slices.Contains(r.Links, tc.link) {
				t.Errorf("missing link %+v in %+v", tc.link, r.Links)
			}
			// A repeated or malformed identity hides nothing else.
			c = resolverScan(t, tc.kind, append(tc.rows, tc.rows[0], `{"Id":"other"}`)...)
			if c.Status != inventory.Incomplete || len(c.Resources) != len(tc.want) {
				t.Error(c)
			}
		})
	}
	// Another object's ARN is not evidence for this endpoint.
	c := resolverScan(t, "aws_route53_resolver_endpoint", `{"Id":"`+resolverIn+`","Arn":"`+resolverARN+`resolver-endpoint/rslvr-in-0123456789abcdef1","Status":"OPERATIONAL"}`)
	if len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" {
		t.Error(c)
	}
}

func TestInventoryResolverPages(t *testing.T) {
	for kind, l := range resolverLists {
		for _, mode := range []string{"denied", "later-denied", "malformed", "repeated", "empty"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				calls := 0
				c := dataScan(t, kind, func(r *http.Request) (*http.Response, error) {
					calls++
					switch {
					case arnLastSegment(r.Header.Get("X-Amz-Target"), ".") != l.op || calls > 2:
						t.Fatal("unexpected read")
					case mode == "denied" || mode == "later-denied" && calls == 2:
						return sqsDiscoveryResponse(400, resolverDeny)
					case mode == "malformed":
						return sqsDiscoveryResponse(200, `{}`)
					case mode == "empty":
						return sqsDiscoveryResponse(200, `{"`+l.list+`":[]}`)
					}
					return sqsDiscoveryResponse(200, `{"`+l.list+`":[],"NextToken":"next"}`)
				})
				want := map[string]string{"denied": inventory.Denied, "empty": inventory.Complete}[mode]
				if want == "" {
					want = inventory.Incomplete
				}
				if c.Status != want || len(c.Resources) != 0 || mode == "denied" && c.Permission != "route53resolver:"+l.op {
					t.Fatal(c)
				}
			})
		}
	}
}

// A denied detail keeps the group and the rest of the list visible.
func TestInventoryResolverFirewallGroupDetail(t *testing.T) {
	c := dataScan(t, "aws_route53_resolver_firewall_rule_group", func(r *http.Request) (*http.Response, error) {
		if arnLastSegment(r.Header.Get("X-Amz-Target"), ".") == "ListFirewallRuleGroups" {
			return sqsDiscoveryResponse(200, `{"FirewallRuleGroups":[{"Id":"`+resolverGroup+`","OwnerId":"123456789012"},{"Id":"rslvr-frg-0123456789abcdee","OwnerId":"222222222222","ShareStatus":"SHARED_WITH_ME"}]}`)
		}
		return sqsDiscoveryResponse(400, resolverDeny)
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 2 || c.Permission != "" {
		t.Fatal(c)
	}
	if r := groupRow(t, c, resolverGroup); r.Ownership != "unknown" || r.Config["status"] != "" {
		t.Error(r)
	}
	if r := groupRow(t, c, "rslvr-frg-0123456789abcdee"); r.OwnerAccount != "222222222222" {
		t.Error(r)
	}
}
