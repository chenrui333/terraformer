// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"cmp"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	urlType       = "aws_lambda_function_url"
	providersType = "aws_ecs_cluster_capacity_providers"
	webFunction   = "arn:aws:lambda:us-east-1:" + testAccount + ":function:web"
	devCluster    = "arn:aws:ecs:us-east-1:" + testAccount + ":cluster/dev"
)

// The provider keeps an ARN that it was given in the state ID. The ARN and the
// name are the same object, so together they are duplicate owners.
func TestARNStateForms(t *testing.T) {
	for _, tc := range []struct{ kind, key, attrs, plain string }{
		{urlType, "web", `"id":"` + webFunction + `","function_name":"` + webFunction + `","qualifier":"","function_arn":"` + webFunction + `"`, `"id":"web"`},
		{urlType, "web/live", `"id":"` + webFunction + `/live","function_name":"` + webFunction + `","qualifier":"live","function_arn":"` + webFunction + `:live"`, `"id":"web/live"`},
		{urlType, "web/live", `"id":"` + webFunction + `/live"`, `"id":"web/live","function_name":"web","qualifier":"live","function_arn":"` + webFunction + `"`},
		{providersType, "dev", `"id":"` + devCluster + `","cluster_name":"dev"`, `"id":"dev","cluster_name":"dev"`},
	} {
		t.Run(tc.kind+"/"+tc.key, func(t *testing.T) {
			long, short := tc.kind+` "attributes":{`+tc.attrs+`}`, tc.kind+` "attributes":{`+tc.plain+`}`
			for want, instances := range map[string][]string{"managed": {long}, "duplicate_owners": {long, short}} {
				r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", identityRows(tc.kind, tc.key)), []string{identityState(t, "", instances...)}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
				if err != nil || r.Unsupported != 0 || len(r.Findings) != 1 || r.Findings[0].Status != want {
					t.Errorf("want %s, got %+v, %v", want, r, err)
				}
			}
		})
	}
}

// A form that could name more than one object stays unsupported. Fields that
// name different objects stop the review.
func TestARNStateFormLimits(t *testing.T) {
	for _, tc := range []struct{ name, kind, attrs, want string }{
		// The provider sends both qualifiers and Lambda decides.
		{"qualified ARN", urlType, `"id":"` + webFunction + `:live"`, "unsupported"},
		{"two qualifiers", urlType, `"id":"` + webFunction + `:live/next"`, "unsupported"},
		{"partial ARN", urlType, `"id":"` + testAccount + `:function:web"`, "unsupported"},
		{"not a cluster", providersType, `"id":"arn:aws:ecs:us-east-1:` + testAccount + `:service/dev"`, "unsupported"},
		{"another function", urlType, `"id":"` + webFunction + `","function_arn":"` + webFunction + `-2"`, ""},
		{"another alias", urlType, `"id":"web/live","function_arn":"` + webFunction + `:next"`, ""},
		{"another qualifier", urlType, `"id":"` + webFunction + `/live","qualifier":"next"`, ""},
		{"another cluster", providersType, `"id":"` + devCluster + `","cluster_name":"prod"`, ""},
		{"another account", providersType, `"id":"arn:aws:ecs:us-east-1:210987654321:cluster/dev"`, ""},
		{"another region", urlType, `"id":"arn:aws:lambda:us-west-2:` + testAccount + `:function:web"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := identityState(t, "", tc.kind+` "attributes":{`+tc.attrs+`}`)
			key := map[string]string{urlType: "web", providersType: "dev"}[tc.kind]
			r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", identityRows(tc.kind, key)), []string{state}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
			if tc.want == "" {
				if err == nil {
					t.Fatalf("accepted conflicting fields: %+v", r)
				}
				return
			}
			if err != nil || r.Unsupported != 1 || len(r.Findings) != 1 || r.Findings[0].Status != tc.want || len(r.Findings[0].Owners) != 0 {
				t.Fatalf("want %s, got %+v, %v", tc.want, r, err)
			}
		})
	}
}

func TestDefaultDHCPOptionsOwner(t *testing.T) {
	const kind, id = "aws_vpc_dhcp_options", "dopt-0123456789abcdef0"
	attrs := `"attributes":{"id":"` + id + `","owner_id":"` + testAccount + `","arn":"arn:aws:ec2:us-east-1:` + testAccount + `:dhcp-options/` + id + `"}`
	row := identityRows(kind, id)
	row.Resources[0].Ownership, row.Resources[0].Evidence = "external", []string{"provider-managed"}
	for _, instances := range [][]string{
		{"aws_default_vpc_dhcp_options " + attrs},
		{"aws_default_vpc_dhcp_options " + attrs, kind + " " + attrs},
	} {
		r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", inventory.Collection{Type: kind, Status: inventory.Complete, Resources: row.Resources}),
			[]string{identityState(t, "", instances...)}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
		if err != nil || r.Unsupported != 0 || len(r.Findings) != 1 || len(r.Findings[0].Owners) != len(instances) || r.Findings[0].Block != "" {
			t.Errorf("want %d owners, got %+v, %v", len(instances), r, err)
		}
	}
}

// The provider joins these IDs with its own separator. An ID in the form of the
// inventory names something else, and so do attributes that disagree with it.
func TestSettingStateForms(t *testing.T) {
	const (
		invoke = "aws_lambda_function_event_invoke_config"
		warm   = "aws_lambda_provisioned_concurrency_config"
		table  = "tgw-rtb-0123456789abcdef0"
		group  = "rslvr-frg-0123456789abcdef"
		domain = "rslvr-fdl-0123456789abcdef"
	)
	for _, tc := range []struct{ kind, key, attrs, want string }{
		{invoke, "web/live", `"id":"web:live","function_name":"web","qualifier":"live"`, "managed"},
		{invoke, "web/live", `"id":"` + webFunction + `:live","function_name":"` + webFunction + `","qualifier":"live"`, "managed"},
		{invoke, "web", `"id":"web:$LATEST","function_name":"web","qualifier":"$LATEST"`, "managed"},
		{invoke, "web/live", `"id":"web/live"`, "unsupported"},
		{invoke, "web/live", `"id":"web:live/next"`, "unsupported"},
		{invoke, "web/live", `"id":"web:live:next"`, "unsupported"},
		{invoke, "web/live", `"id":"web:live","function_name":"other"`, ""},
		{invoke, "web/live", `"id":"web:live","function_name":"` + webFunction + `-2"`, ""},
		{invoke, "web/live", `"id":"web:live","qualifier":"blue"`, ""},
		{invoke, "web", `"id":"web","qualifier":"blue"`, ""},
		{warm, "web,live", `"id":"web,live","function_name":"web","qualifier":"live"`, "managed"},
		{warm, "web,live", `"id":"web:live"`, "unsupported"},
		{warm, "web,live", `"id":"web,live","function_name":"other"`, ""},
		{warm, "web,live", `"id":"web,live","qualifier":"blue"`, ""},
		{"aws_s3_bucket_metric", "logs:all", `"id":"logs:all","bucket":"logs","name":"all"`, "managed"},
		{"aws_s3_bucket_metric", "logs:all", `"id":"logs:all","bucket":"other"`, ""},
		{"aws_s3_bucket_analytics_configuration", "logs:all", `"id":"logs:all","name":"other"`, ""},
		{"aws_ec2_transit_gateway_prefix_list_reference", table + "_pl-01234567", `"id":"` + table + `_pl-01234567","transit_gateway_route_table_id":"` + table + `"`, "managed"},
		{"aws_ec2_transit_gateway_prefix_list_reference", table + "_pl-01234567", `"id":"` + table + `_pl-01234567","prefix_list_id":"pl-76543210"`, ""},
		{"aws_ec2_transit_gateway_policy_table_association", "tgw-ptb-01234567_tgw-attach-01234567", `"id":"tgw-ptb-01234567_tgw-attach-01234567","transit_gateway_attachment_id":"tgw-attach-76543210"`, ""},
		{"aws_route53_resolver_firewall_rule", group + ":" + domain, `"id":"` + group + `:` + domain + `","firewall_domain_list_id":"` + domain + `"`, "managed"},
		{"aws_route53_resolver_firewall_rule", group + ":" + domain, `"id":"` + group + `:` + domain + `","firewall_rule_group_id":"rslvr-frg-ffffffffffffffff"`, ""},
		{"aws_route53_resolver_firewall_rule", group + ":rslvr-ftp-aaaaaaaa", `"id":"` + group + `:rslvr-ftp-aaaaaaaa","firewall_threat_protection_id":"rslvr-ftp-aaaaaaaa","firewall_domain_list_id":""`, "managed"},
		{"aws_route53_resolver_firewall_rule", group + ":rslvr-ftp-aaaaaaaa", `"id":"` + group + `:rslvr-ftp-aaaaaaaa","firewall_threat_protection_id":"rslvr-ftp-bbbbbbbb"`, ""},
		{"aws_route53_resolver_firewall_rule", group + ":" + domain, `"id":"` + group + `:` + domain + `","firewall_domain_list_id":"` + domain + `","firewall_threat_protection_id":"rslvr-ftp-bbbbbbbb"`, ""},
		{"aws_route53_resolver_firewall_domain_list", domain, `"id":"` + domain + `","arn":"arn:aws:route53resolver:us-east-1:` + testAccount + `:firewall-domain-list/` + domain + `"`, "managed"},
		{"aws_route53_resolver_firewall_domain_list", domain, `"id":"` + domain + `","arn":"arn:aws:route53resolver:us-east-1:` + testAccount + `:firewall-domain-list/rslvr-fdl-ffffffffffffffff"`, ""},
		{"aws_ec2_transit_gateway_policy_table", "tgw-ptb-01234567", `"id":"tgw-ptb-01234567","arn":"arn:aws:ec2:us-east-1:` + testAccount + `:transit-gateway-policy-table/tgw-ptb-76543210"`, ""},
		{"aws_backup_vault_policy", "archive", `"id":"archive","backup_vault_arn":"arn:aws:backup:us-east-1:` + testAccount + `:backup-vault:archive"`, "managed"},
		{"aws_backup_vault_policy", "archive", `"id":"archive","backup_vault_arn":"arn:aws:backup:us-east-1:210987654321:backup-vault:archive"`, ""},
		{"aws_backup_vault_notifications", "archive", `"id":"archive","backup_vault_arn":"arn:aws:backup:us-west-2:` + testAccount + `:backup-vault:archive"`, ""},
		{"aws_backup_vault_policy", "archive", `"id":"archive","backup_vault_name":"archive"`, "managed"},
		{"aws_backup_vault_notifications", "archive", `"id":"archive","backup_vault_name":"other"`, ""},
		{"aws_db_proxy_default_target_group", "orders", `"id":"orders","db_proxy_name":"other"`, ""},
	} {
		c := identityRows(tc.kind, tc.key)
		r, err := reviewState(t, "us-east-1", c, tc.kind+` "attributes":{`+tc.attrs+`}`)
		switch {
		case tc.want == "":
			if err == nil {
				t.Errorf("%s: accepted contradictory fields: %s: %+v", tc.kind, tc.attrs, r)
			}
		case err != nil || (r.Findings[0].Status == "managed") != (tc.want == "managed") || (r.Unsupported == 0) != (tc.want == "managed"):
			t.Errorf("%s: %s: want %s, got %+v, %v", tc.kind, tc.attrs, tc.want, r, err)
		}
	}
	if _, err := reviewState(t, "global", identityRows("aws_cloudfront_monitoring_subscription", "E2EXAMPLE1"), `aws_cloudfront_monitoring_subscription "attributes":{"id":"E2EXAMPLE1","distribution_id":"E2EXAMPLE2"}`); err == nil {
		t.Error("accepted the subscription of another distribution")
	}
}

// An ARN in state must name exactly the object of the ID, in every part.
func TestSettingARNs(t *testing.T) {
	const (
		store  = "11111111-2222-4333-8444-555555555555"
		domain = "rslvr-fdl-0123456789abcdef"
		table  = "tgw-ptb-01234567"
	)
	for _, tc := range []struct{ kind, id, field, service, region, resource, attrs string }{
		{"aws_cloudfront_function", "rewrite", "arn", "cloudfront", "", "function/rewrite", ""},
		{"aws_cloudfront_key_value_store", store, "arn", "cloudfront", "", "key-value-store/" + store, ""},
		{"aws_route53_resolver_firewall_domain_list", domain, "arn", "route53resolver", "us-east-1", "firewall-domain-list/" + domain, ""},
		{"aws_route53_resolver_dnssec_config", "rdsc-0123456789abcdef", "arn", "route53resolver", "us-east-1", "resolver-dnssec-config/vpc-01234567", `,"resource_id":"vpc-01234567"`},
		{"aws_ec2_transit_gateway_policy_table", table, "arn", "ec2", "us-east-1", "transit-gateway-policy-table/" + table, ""},
		{"aws_db_proxy_default_target_group", "orders", "arn", "rds", "us-east-1", "target-group:prx-tg-0123456789abcdef0", `,"db_proxy_name":"orders"`},
		{"aws_backup_vault_policy", "archive", "backup_vault_arn", "backup", "us-east-1", "backup-vault:archive", ""},
		{"aws_backup_vault_notifications", "archive", "backup_vault_arn", "backup", "us-east-1", "backup-vault:archive", ""},
	} {
		arn := func(partition, service, region, account, resource string) string {
			return strings.Join([]string{"arn", partition, service, region, account, resource}, ":")
		}
		region, elsewhere := cmp.Or(tc.region, "global"), "us-west-2"
		snapshot := identitySnapshot(t, region, identityRows(tc.kind, tc.id))
		if tc.region == "" {
			// Only this version names the partition of a global scan.
			snapshot.Version, snapshot.Provenance = inventory.Version2, &inventory.Provenance{Partition: "aws"}
		}
		for name, raw := range map[string]string{
			"exact":             arn("aws", tc.service, tc.region, testAccount, tc.resource),
			"no ARN":            "",
			"another service":   arn("aws", "s3", tc.region, testAccount, tc.resource),
			"no service":        arn("aws", "", tc.region, testAccount, tc.resource),
			"another region":    arn("aws", tc.service, elsewhere, testAccount, tc.resource),
			"another account":   arn("aws", tc.service, tc.region, "210987654321", tc.resource),
			"no account":        arn("aws", tc.service, tc.region, "", tc.resource),
			"another partition": arn("aws-cn", tc.service, tc.region, testAccount, tc.resource),
			"longer resource":   arn("aws", tc.service, tc.region, testAccount, "x:"+tc.resource),
			"another kind":      arn("aws", tc.service, tc.region, testAccount, "x"+tc.resource),
			"only the resource": tc.resource,
			"no last part":      arn("aws", tc.service, tc.region, testAccount, tc.resource[:strings.LastIndexAny(tc.resource, ":/")+1]),
			"no resource":       arn("aws", tc.service, tc.region, testAccount, ""),
		} {
			state := identityState(t, "", tc.kind+` "attributes":{"id":"`+tc.id+`","`+tc.field+`":"`+raw+`"`+tc.attrs+`}`)
			r, err := CompareSnapshot(snapshot, []string{state}, []string{"1:aws:" + testAccount + ":" + region}, nil, "")
			if accepted := name == "exact" || name == "no ARN"; (err == nil) != accepted || accepted && r.Findings[0].Status != "managed" {
				t.Errorf("%s, %s: %+v, %v", tc.kind, name, r.Findings, err)
			}
		}
		// An ID that this version cannot read is only unsupported. Its ARN still
		// shows whether the state belongs to this account and region.
		for name, raw := range map[string]string{
			"own":               arn("aws", tc.service, tc.region, testAccount, tc.resource),
			"another service":   arn("aws", "s3", tc.region, testAccount, tc.resource),
			"another region":    arn("aws", tc.service, elsewhere, testAccount, tc.resource),
			"another account":   arn("aws", tc.service, tc.region, "210987654321", tc.resource),
			"no account":        arn("aws", tc.service, tc.region, "", tc.resource),
			"another partition": arn("aws-cn", tc.service, tc.region, testAccount, tc.resource),
			"not an ARN":        tc.resource,
		} {
			state := identityState(t, "", tc.kind+` "attributes":{"id":"legacy.id!","`+tc.field+`":"`+raw+`"}`)
			r, err := CompareSnapshot(snapshot, []string{state}, []string{"1:aws:" + testAccount + ":" + region}, nil, "")
			if (err == nil) != (name == "own") || err == nil && r.Unsupported != 1 {
				t.Errorf("%s, unsupported ID and %s: %d unsupported, %v", tc.kind, name, r.Unsupported, err)
			}
		}
	}

	// The ARN of a DNSSEC configuration ends with its VPC.
	for _, attrs := range []string{
		`"arn":"arn:aws:route53resolver:us-east-1:` + testAccount + `:resolver-dnssec-config/"`,
		`"arn":"arn:aws:route53resolver:us-east-1:` + testAccount + `:resolver-dnssec-config/vpc-01234567"`,
		`"arn":"arn:aws:route53resolver:us-east-1:` + testAccount + `:resolver-dnssec-config/vpc-01234567","resource_id":"vpc-76543210"`,
		`"arn":"arn:aws:route53resolver:us-east-1:` + testAccount + `:resolver-dnssec-config/other","resource_id":"other"`,
	} {
		const kind, id = "aws_route53_resolver_dnssec_config", "rdsc-0123456789abcdef"
		if r, err := reviewState(t, "us-east-1", identityRows(kind, id), kind+` "attributes":{"id":"`+id+`",`+attrs+`}`); err == nil {
			t.Errorf("accepted %s: %+v", attrs, r.Findings)
		}
	}
}
