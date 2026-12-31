// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// settingCase answers a request with the first body whose key occurs in its
// URL, target or form. The last answer is the one that names the object.
type settingCase struct {
	kind, id  string
	ownership string
	answers   [][2]string
	want      map[string]string
	links     []string
	absent    string // A detail that proves that the object does not exist.
}

func settingCases() []settingCase {
	const (
		scoped  = ":us-east-1:123456789012:"
		unset   = inventory.NotSet
		vpc     = "vpc-01234567"
		group   = "rslvr-frg-0123456789abcdef"
		domains = "rslvr-fdl-0123456789abcdef"
		table   = "tgw-ptb-01234567"
		routes  = "tgw-rtb-0123456789abcdef0"
		attach  = "tgw-attach-01234567"
		topic   = "arn:aws:sns" + scoped + "backups"
		uuid    = "11111111-2222-4333-8444-555555555555"
		stream  = "arn:aws:kinesis:us-east-1:123456789012:stream/logs"
		pemKey  = "-----BEGIN PUBLIC KEY-----\nAQID\n-----END PUBLIC KEY-----\n"
		vaults  = `{"BackupVaultList":[{"BackupVaultName":"aws/efs/automatic-backup-vault"},{"BackupVaultName":"archive","BackupVaultArn":"arn:aws:backup` + scoped + `backup-vault:archive","VaultType":"BACKUP_VAULT","VaultState":"AVAILABLE"}]}`
		buckets = `<ListAllMyBucketsResult><Buckets><Bucket><Name>logs</Name><BucketRegion>us-east-1</BucketRegion></Bucket></Buckets></ListAllMyBucketsResult>`
		names   = `{"Results":["{\"arn\":\"arn:aws:lambda` + scoped + `function:worker\",\"configuration\":{\"functionName\":\"worker\"}}"]}`
		count   = `{"AccountUsage":{"FunctionCount":1}}`
		worker  = "arn:aws:lambda" + scoped + "function:worker"
	)
	resolver := func(kind, id, operation, list, row string, want map[string]string, ownership string, links ...string) settingCase {
		return settingCase{kind: "aws_route53_resolver_" + kind, id: id, ownership: ownership, want: want, links: links,
			answers: [][2]string{{"." + operation, `{"` + list + `":[{"Id":"` + id + `","OwnerId":"123456789012","ResourceId":"` + vpc + `",` + row + `}]}`}}}
	}
	query := func(action, body string) [2]string {
		return [2]string{"Action=" + action + "&", "<" + action + "Response><" + action + "Result>" + body + "</" + action + "Result></" + action + "Response>"}
	}
	ec2 := func(action, body string) [2]string {
		return [2]string{"Action=" + action + "&", "<" + action + "Response>" + body + "</" + action + "Response>"}
	}
	edge := func(list, item, rows string) string {
		return "<" + list + "><Quantity>1</Quantity><Items><" + item + ">" + rows + "</" + item + "></Items></" + list + ">"
	}
	bucket := func(kind, id, needle, body string, want map[string]string) settingCase {
		return settingCase{kind: "aws_s3_bucket_" + kind, id: id, ownership: "unknown", want: want, links: []string{"aws_s3_bucket/logs"}, answers: [][2]string{{needle, body}, {"max-buckets", buckets}}}
	}
	return []settingCase{
		resolver("config", "rslvr-rc-0123456789abcdef", "ListResolverConfigs", "ResolverConfigs", `"AutodefinedReverse":"DISABLED"`, map[string]string{"autodefined_reverse": "DISABLED"}, "account", "aws_vpc/"+vpc),
		resolver("config", "rslvr-rc-0123456789abcdef", "ListResolverConfigs", "ResolverConfigs", `"AutodefinedReverse":"ENABLED"`, map[string]string{"autodefined_reverse": "ENABLED"}, "unknown", "aws_vpc/"+vpc),
		resolver("dnssec_config", "rdsc-0123456789abcdef", "ListResolverDnssecConfigs", "ResolverDnssecConfigs", `"ValidationStatus":"ENABLED"`, map[string]string{"validation_status": "ENABLED"}, "account", "aws_vpc/"+vpc),
		resolver("firewall_config", "rslvr-fc-0123456789abcdef", "ListFirewallConfigs", "FirewallConfigs", `"FirewallFailOpen":"DISABLED"`, map[string]string{"firewall_fail_open": "DISABLED"}, "unknown", "aws_vpc/"+vpc),
		{kind: "aws_route53_resolver_firewall_domain_list", id: domains, ownership: "account", want: map[string]string{"status": "COMPLETE", "domain_count": "3"}, answers: [][2]string{
			{".GetFirewallDomainList", `{"FirewallDomainList":{"Id":"` + domains + `","Status":"COMPLETE","DomainCount":3,"StatusMessage":"private-response"}}`},
			{".ListFirewallDomainLists", `{"FirewallDomainLists":[{"Id":"` + domains + `","Arn":"arn:aws:route53resolver` + scoped + `firewall-domain-list/` + domains + `","Name":"blocked"}]}`}}},
		{kind: "aws_route53_resolver_firewall_rule", id: group + ":" + domains, ownership: "account", links: []string{"aws_route53_resolver_firewall_domain_list/" + domains, "aws_route53_resolver_firewall_rule_group/" + group},
			want: map[string]string{"action": "BLOCK", "priority": "100", "block_response": "OVERRIDE", "block_override_dns_type": "CNAME", "block_override_ttl": "60", "confidence_threshold": unset, "dns_threat_protection": unset, "firewall_domain_redirection_action": "INSPECT_REDIRECTION_DOMAIN"},
			answers: [][2]string{
				{".ListFirewallRules", `{"FirewallRules":[{"FirewallRuleGroupId":"` + group + `","FirewallDomainListId":"` + domains + `","Name":"deny","Priority":100,"Action":"BLOCK","BlockResponse":"OVERRIDE","BlockOverrideDnsType":"CNAME","BlockOverrideTtl":60,"BlockOverrideDomain":"private-response","FirewallDomainRedirectionAction":"INSPECT_REDIRECTION_DOMAIN"}]}`},
				// Nobody can change the rules of a shared group here.
				{".ListFirewallRuleGroups", `{"FirewallRuleGroups":[{"Id":"rslvr-frg-aaaaaaaaaaaaaaaa","OwnerId":"210987654321"},{"Id":"` + group + `","OwnerId":"123456789012"}]}`}}},

		{kind: "aws_backup_vault_policy", id: "archive", ownership: "account", links: []string{"aws_backup_vault/archive"}, absent: "ResourceNotFoundException",
			want: map[string]string{"statement_count": "2", "deny_statement_count": "1", "any_principal": "true"}, answers: [][2]string{
				{"/access-policy", `{"BackupVaultName":"archive","Policy":"{\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":{\"AWS\":[\"arn:aws:iam::210987654321:root\",\"*\"]},\"Sid\":\"private-response\"},{\"Effect\":\"Deny\",\"Principal\":\"*\"}]}"}`}, {"/backup-vaults", vaults}}},
		{kind: "aws_backup_vault_notifications", id: "archive", ownership: "account", links: []string{"aws_backup_vault/archive", "aws_sns_topic/" + topic}, absent: "ResourceNotFoundException",
			want: map[string]string{"backup_vault_events": "BACKUP_JOB_COMPLETED,RESTORE_JOB_STARTED"}, answers: [][2]string{
				{"/notification-configuration", `{"BackupVaultName":"archive","SNSTopicArn":"` + topic + `","BackupVaultEvents":["RESTORE_JOB_STARTED","BACKUP_JOB_COMPLETED"]}`}, {"/backup-vaults", vaults}}},

		bucket("accelerate_configuration", "logs", "accelerate", `<AccelerateConfiguration><Status>Suspended</Status></AccelerateConfiguration>`, map[string]string{"status": "Suspended"}),
		bucket("request_payment_configuration", "logs", "requestPayment", `<RequestPaymentConfiguration><Payer>Requester</Payer></RequestPaymentConfiguration>`, map[string]string{"payer": "Requester"}),
		bucket("website_configuration", "logs", "website", `<WebsiteConfiguration><IndexDocument><Suffix>index.html</Suffix></IndexDocument><RoutingRules><RoutingRule><Redirect><HostName>private-response</HostName></Redirect></RoutingRule></RoutingRules></WebsiteConfiguration>`,
			map[string]string{"index_document": "index.html", "error_document": unset, "redirect_all_requests": "false", "routing_rule_count": "1"}),
		bucket("website_configuration", "logs", "website", `<WebsiteConfiguration><RedirectAllRequestsTo><HostName>private-response</HostName></RedirectAllRequestsTo></WebsiteConfiguration>`,
			map[string]string{"index_document": unset, "error_document": unset, "redirect_all_requests": "true", "routing_rule_count": "0"}),
		bucket("analytics_configuration", "logs:usage", "analytics", `<R><AnalyticsConfiguration><Id>usage</Id><Filter><Prefix>private-response</Prefix></Filter><StorageClassAnalysis/></AnalyticsConfiguration><IsTruncated>false</IsTruncated></R>`, map[string]string{"filtered": "true", "export_configured": "false"}),
		bucket("intelligent_tiering_configuration", "logs:cold", "intelligent-tiering", `<R><IntelligentTieringConfiguration><Id>cold</Id><Status>Enabled</Status><Tiering><AccessTier>ARCHIVE_ACCESS</AccessTier><Days>90</Days></Tiering></IntelligentTieringConfiguration><IsTruncated>false</IsTruncated></R>`,
			map[string]string{"status": "Enabled", "filtered": "false", "archive_access_days": "90", "deep_archive_access_days": unset}),
		bucket("inventory", "logs:weekly", "inventory", `<R><InventoryConfiguration><Id>weekly</Id><IsEnabled>true</IsEnabled><IncludedObjectVersions>Current</IncludedObjectVersions><Schedule><Frequency>Weekly</Frequency></Schedule><OptionalFields><Field>Size</Field><Field>ETag</Field></OptionalFields>
			<Destination><S3BucketDestination><Bucket>arn:aws:s3:::private-response</Bucket><Format>Parquet</Format></S3BucketDestination></Destination></InventoryConfiguration><IsTruncated>false</IsTruncated></R>`,
			map[string]string{"enabled": "true", "filtered": "false", "frequency": "Weekly", "included_object_versions": "Current", "format": "Parquet", "optional_fields": "ETag,Size"}),
		bucket("metric", "logs:requests", "metrics", `<R><MetricsConfiguration><Id>requests</Id></MetricsConfiguration><IsTruncated>false</IsTruncated></R>`, map[string]string{"filtered": "false"}),

		{kind: "aws_cloudfront_function", id: "rewrite", ownership: "account", want: map[string]string{"runtime": "cloudfront-js-2.0", "status": "DEPLOYED", "key_value_store_count": "1"}, links: []string{"aws_cloudfront_key_value_store/" + uuid},
			answers: [][2]string{{"/function?Stage=DEVELOPMENT", edge("FunctionList", "FunctionSummary", `<Name>rewrite</Name><Status>DEPLOYED</Status><FunctionConfig><Comment>private-response</Comment><Runtime>cloudfront-js-2.0</Runtime>
				<KeyValueStoreAssociations><Quantity>1</Quantity><Items><KeyValueStoreAssociation><KeyValueStoreARN>arn:aws:cloudfront::123456789012:key-value-store/`+uuid+`</KeyValueStoreARN></KeyValueStoreAssociation></Items></KeyValueStoreAssociations></FunctionConfig>
				<FunctionMetadata><FunctionARN>arn:aws:cloudfront::123456789012:function/rewrite</FunctionARN><Stage>DEVELOPMENT</Stage></FunctionMetadata>`)}}},
		{kind: "aws_cloudfront_key_group", id: uuid, ownership: "unknown", want: map[string]string{"key_count": "1"}, links: []string{"aws_cloudfront_public_key/KSIGNEREXAMPLE"},
			answers: [][2]string{{"/key-group", edge("KeyGroupList", "KeyGroupSummary", `<KeyGroup><Id>`+uuid+`</Id><KeyGroupConfig><Name>signers</Name><Comment>private-response</Comment><Items><PublicKey>KSIGNEREXAMPLE</PublicKey></Items></KeyGroupConfig></KeyGroup>`)}}},
		{kind: "aws_cloudfront_key_value_store", id: uuid, ownership: "account", want: map[string]string{"status": "READY"},
			answers: [][2]string{{"/key-value-store", edge("KeyValueStoreList", "KeyValueStore", `<Id>`+uuid+`</Id><Name>routes</Name><Status>READY</Status><Comment>private-response</Comment><ARN>arn:aws:cloudfront::123456789012:key-value-store/`+uuid+`</ARN>`)}}},
		// The fingerprint covers the bytes of the key, not its text.
		{kind: "aws_cloudfront_public_key", id: "KSIGNEREXAMPLE", ownership: "unknown", want: map[string]string{"key_fingerprint": fmt.Sprintf("%x", sha256.Sum256([]byte{1, 2, 3}))},
			answers: [][2]string{{"/public-key", edge("PublicKeyList", "PublicKeySummary", `<Id>KSIGNEREXAMPLE</Id><Name>signer</Name><Comment>private-response</Comment><EncodedKey>`+pemKey+`</EncodedKey>`)}}},
		{kind: "aws_cloudfront_realtime_log_config", id: "arn:aws:cloudfront::123456789012:realtime-log-config/live", ownership: "account", want: map[string]string{"sampling_rate": "50", "fields": "c-ip,timestamp", "endpoint_count": "1"},
			links: []string{"aws_iam_role/logs", "aws_kinesis_stream/" + stream}, answers: [][2]string{{"/realtime-log-config", `<RealtimeLogConfigs><IsTruncated>false</IsTruncated><Items><member><ARN>arn:aws:cloudfront::123456789012:realtime-log-config/live</ARN><Name>live</Name><SamplingRate>50</SamplingRate>
				<Fields><Field>timestamp</Field><Field>c-ip</Field></Fields><EndPoints><member><StreamType>Kinesis</StreamType><KinesisStreamConfig><RoleARN>arn:aws:iam::123456789012:role/logs</RoleARN><StreamARN>` + stream + `</StreamARN></KinesisStreamConfig></member></EndPoints></member></Items></RealtimeLogConfigs>`}}},
		{kind: "aws_cloudfront_monitoring_subscription", id: "E2EXAMPLE1", ownership: "account", want: map[string]string{"realtime_metrics_subscription_status": "Enabled"}, links: []string{"aws_cloudfront_distribution/E2EXAMPLE1"}, absent: "NoSuchMonitoringSubscription",
			answers: [][2]string{{"/monitoring-subscription", `<MonitoringSubscription><RealtimeMetricsSubscriptionConfig><RealtimeMetricsSubscriptionStatus>Enabled</RealtimeMetricsSubscriptionStatus></RealtimeMetricsSubscriptionConfig></MonitoringSubscription>`},
				{"/distribution", edgeList("aws_cloudfront_distribution", "", edgeDistribution("E2EXAMPLE1"))}}},

		// Lambda names the unpublished version of a function without a qualifier.
		{kind: "aws_lambda_function_event_invoke_config", id: "worker", ownership: "account", want: map[string]string{"maximum_event_age_in_seconds": "60", "maximum_retry_attempts": "0", "success_destination": "sns", "failure_destination": unset}, links: []string{"aws_lambda_function/worker", "aws_sns_topic/" + topic},
			answers: [][2]string{{"SelectResourceConfig", names}, {"/account-settings", count}, {"/event-invoke-config", `{"FunctionEventInvokeConfigs":[{"FunctionArn":"` + worker + `:$LATEST","MaximumEventAgeInSeconds":60,"MaximumRetryAttempts":0,"DestinationConfig":{"OnSuccess":{"Destination":"` + topic + `"}}}]}`}}},
		{kind: "aws_lambda_provisioned_concurrency_config", id: "worker,prod", ownership: "account", want: map[string]string{"provisioned_concurrent_executions": "5", "status": "READY"}, links: []string{"aws_lambda_alias/" + worker + ":prod", "aws_lambda_function/worker"},
			answers: [][2]string{{"SelectResourceConfig", names}, {"/account-settings", count}, {"/provisioned-concurrency", `{"ProvisionedConcurrencyConfigs":[{"FunctionArn":"` + worker + `:prod","RequestedProvisionedConcurrentExecutions":5,"AllocatedProvisionedConcurrentExecutions":3,"Status":"READY"}]}`}}},

		{kind: "aws_ec2_transit_gateway_policy_table", id: table, ownership: "unknown", want: map[string]string{"state": "available"}, links: []string{"aws_ec2_transit_gateway/tgw-0123456789abcdef0"},
			answers: [][2]string{ec2("DescribeTransitGatewayPolicyTables", `<transitGatewayPolicyTables><item><transitGatewayPolicyTableId>`+table+`</transitGatewayPolicyTableId><transitGatewayId>tgw-0123456789abcdef0</transitGatewayId><state>available</state><tagSet/></item></transitGatewayPolicyTables>`)}},
		{kind: "aws_ec2_transit_gateway_policy_table_association", id: table + "_" + attach, ownership: "unknown", want: map[string]string{"state": "associated", "resource_type": "peering"}, links: []string{"aws_ec2_transit_gateway_policy_table/" + table},
			answers: [][2]string{ec2("GetTransitGatewayPolicyTableAssociations", `<associations><item><transitGatewayPolicyTableId>`+table+`</transitGatewayPolicyTableId><transitGatewayAttachmentId>`+attach+`</transitGatewayAttachmentId><resourceType>peering</resourceType><state>associated</state></item></associations>`),
				ec2("DescribeTransitGatewayPolicyTables", `<transitGatewayPolicyTables><item><transitGatewayPolicyTableId>`+table+`</transitGatewayPolicyTableId><state>available</state></item></transitGatewayPolicyTables>`)}},
		{kind: "aws_ec2_transit_gateway_prefix_list_reference", id: routes + "_pl-01234567", ownership: "unknown", want: map[string]string{"state": "available", "blackhole": "true"}, links: []string{"aws_ec2_managed_prefix_list/pl-01234567", "aws_ec2_transit_gateway_route_table/" + routes},
			answers: [][2]string{ec2("GetTransitGatewayPrefixListReferences", `<transitGatewayPrefixListReferenceSet><item><transitGatewayRouteTableId>`+routes+`</transitGatewayRouteTableId><prefixListId>pl-01234567</prefixListId><prefixListOwnerId>123456789012</prefixListOwnerId><blackhole>true</blackhole><state>available</state></item></transitGatewayPrefixListReferenceSet>`),
				ec2("DescribeTransitGatewayRouteTables", `<transitGatewayRouteTables><item><transitGatewayRouteTableId>`+routes+`</transitGatewayRouteTableId><state>available</state></item></transitGatewayRouteTables>`)}},

		{kind: "aws_iam_saml_provider", id: "arn:aws:iam::123456789012:saml-provider/corp", ownership: "account", want: map[string]string{"valid_until": "2030-01-02T03:04:05Z"},
			answers: [][2]string{query("ListSAMLProviders", `<SAMLProviderList><member><Arn>arn:aws:iam::123456789012:saml-provider/corp</Arn><ValidUntil>2030-01-02T03:04:05Z</ValidUntil></member></SAMLProviderList>`)}},
		{kind: "aws_db_proxy_default_target_group", id: "orders", ownership: "unknown", links: []string{"aws_db_proxy/orders"},
			want: map[string]string{"connection_borrow_timeout": "120", "max_connections_percent": "90", "max_idle_connections_percent": "50", "session_pinning_filters": unset},
			answers: [][2]string{query("DescribeDBProxyTargetGroups", `<TargetGroups><member><DBProxyName>orders</DBProxyName><IsDefault>true</IsDefault><TargetGroupName>default</TargetGroupName><TargetGroupArn>arn:aws:rds`+scoped+`target-group:prx-tg-1</TargetGroupArn>
				<ConnectionPoolConfig><MaxConnectionsPercent>90</MaxConnectionsPercent><MaxIdleConnectionsPercent>50</MaxIdleConnectionsPercent><ConnectionBorrowTimeout>120</ConnectionBorrowTimeout><InitQuery>private-response</InitQuery></ConnectionPoolConfig></member></TargetGroups>`),
				query("DescribeDBProxies", `<DBProxies><member><DBProxyName>orders</DBProxyName></member></DBProxies>`)}},
	}
}

// scan replaces the answer with this index by an error with that code.
func (tc settingCase) scan(t *testing.T, failed int, code string) inventory.Collection {
	t.Helper()
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		request := r.URL.String() + " " + r.Header.Get("X-Amz-Target") + " "
		if r.Body != nil {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			request += string(body) + "&"
		}
		for i, answer := range tc.answers {
			if !strings.Contains(request, answer[0]) {
				continue
			}
			if i != failed {
				return discoveryXML(200, answer[1])
			}
			res, err := discoveryXML(403, `<ErrorResponse><Error><Code>`+code+`</Code><Message>no</Message></Error></ErrorResponse>`)
			if strings.HasPrefix(answer[1], "{") {
				res, err = discoveryXML(403, `{"__type":"`+code+`","message":"no"}`)
			}
			res.Header.Set("X-Amzn-Errortype", code)
			return res, err
		}
		t.Fatalf("unexpected request %s", request)
		return nil, nil
	})
	spec, _ := inventory.Lookup(tc.kind)
	region := cfg.Region
	if spec.Global {
		region = "global"
	}
	s, err := scanInventoryVersion(t.Context(), cfg, region, []string{tc.kind}, inventory.Version, nil)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := json.Marshal(s); err != nil || strings.Contains(string(raw), "private-response") || strings.Contains(string(raw), "not-for-output") {
		t.Fatalf("exported private data: %s, %v", raw, err)
	}
	return s.Collections[0]
}

func TestInventorySettings(t *testing.T) {
	covered := map[string]bool{}
	for _, tc := range settingCases() {
		covered[tc.kind] = true
		t.Run(tc.kind, func(t *testing.T) {
			spec, _ := inventory.Lookup(tc.kind)
			c := tc.scan(t, -1, "")
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatalf("%+v", c)
			}
			r := c.Resources[0]
			if r.ID != tc.id || !spec.StateID.MatchString(r.ID) || r.Ownership != tc.ownership || !maps.Equal(r.Config, tc.want) {
				t.Fatalf("got %+v, want %s %v", r, tc.ownership, tc.want)
			}
			if got := slices.Sorted(maps.Keys(r.Config)); !slices.Equal(got, slices.Sorted(slices.Values(spec.Fields))) {
				t.Fatalf("fields %v do not cover %v", got, spec.Fields)
			}
			links := make([]string, len(r.Links))
			for i, link := range r.Links {
				links[i] = link.Type + "/" + link.ID
			}
			slices.Sort(links)
			if !slices.Equal(links, tc.links) {
				t.Fatalf("links %v, want %v", links, tc.links)
			}
			// A read that fails never shows that there is nothing.
			for i := range tc.answers {
				if c := tc.scan(t, i, "AccessDeniedException"); c.Status == inventory.Complete {
					t.Errorf("without %s: %+v", tc.answers[i][0], c)
				}
			}
			if tc.absent != "" {
				if c := tc.scan(t, 0, tc.absent); c.Status != inventory.Complete || len(c.Resources) != 0 {
					t.Errorf("%s: %+v", tc.absent, c)
				}
			}
		})
	}
	if len(covered) != 27 {
		t.Errorf("%d types", len(covered))
	}
}

// detail scans one of the cases above with another first answer.
func detail(t *testing.T, kind, body string) inventory.Collection {
	t.Helper()
	for _, tc := range settingCases() {
		if tc.kind == kind {
			tc.answers = slices.Clone(tc.answers)
			tc.answers[0][1] = body
			return tc.scan(t, -1, "")
		}
	}
	t.Fatalf("no case for %s", kind)
	return inventory.Collection{}
}

// Policies and notifications exist on every kind of vault. A request for one
// kind would prove that those of the others do not exist.
func TestSettingsOfAllVaults(t *testing.T) {
	const prefix = `"BackupVaultArn":"arn:aws:backup:us-east-1:123456789012:backup-vault:`
	kinds := map[string]string{"archive": "BACKUP_VAULT", "gapped": "LOGICALLY_AIR_GAPPED_BACKUP_VAULT", "onsite": "LOCAL_BACKUP_VAULT", "restored": "RESTORE_ACCESS_BACKUP_VAULT"}
	for kind, answer := range map[string]string{
		"aws_backup_vault_policy":        `{"BackupVaultName":"%s","Policy":"{\"Statement\":{\"Effect\":\"Deny\",\"Principal\":\"*\"}}"}`,
		"aws_backup_vault_notifications": `{"BackupVaultName":"%s","SNSTopicArn":"arn:aws:sns:us-east-1:123456789012:backups","BackupVaultEvents":["BACKUP_JOB_FAILED"]}`,
	} {
		c := computeFixture(t, kind, func(r *http.Request) (*http.Response, error) {
			if name, rest, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/backup-vaults/"), "/"); ok && rest != "" && kinds[name] != "" {
				return discoveryXML(200, strings.Replace(answer, "%s", name, 1))
			}
			if strings.TrimSuffix(r.URL.Path, "/") != "/backup-vaults" {
				t.Fatalf("unexpected request %s", r.URL)
			}
			var rows []string
			for _, name := range slices.Sorted(maps.Keys(kinds)) {
				if wanted := r.URL.Query().Get("vaultType"); wanted == "" || wanted == kinds[name] {
					rows = append(rows, `{"BackupVaultName":"`+name+`",`+prefix+name+`","VaultType":"`+kinds[name]+`","VaultState":"AVAILABLE"}`)
				}
			}
			return discoveryXML(200, `{"BackupVaultList":[`+strings.Join(rows, ",")+`]}`)
		})
		if c.Status != inventory.Complete || len(c.Resources) != len(kinds) {
			t.Errorf("%s: %d of %d vaults: %+v", kind, len(c.Resources), len(kinds), c)
		}
		for _, r := range c.Resources {
			// Only a standard vault is an aws_backup_vault.
			if standard := slices.ContainsFunc(r.Links, func(l inventory.Link) bool { return l.Type == "aws_backup_vault" }); standard != (r.ID == "archive") {
				t.Errorf("%s: %+v", kind, r)
			}
		}
	}
}

// An answer that leaves out or contradicts a part describes no object, and
// does not prove that there is none.
func TestSettingsIncompleteAnswers(t *testing.T) {
	const (
		topic = `"SNSTopicArn":"arn:aws:sns:us-east-1:123456789012:backups"`
		event = `"BackupVaultEvents":["BACKUP_JOB_FAILED"]`
		uuid  = "11111111-2222-4333-8444-555555555555"
	)
	function := func(store string) string {
		return `<FunctionList><Quantity>1</Quantity><Items><FunctionSummary><Name>rewrite</Name><Status>DEPLOYED</Status><FunctionConfig><Runtime>cloudfront-js-2.0</Runtime>
			<KeyValueStoreAssociations><Quantity>1</Quantity><Items><KeyValueStoreAssociation><KeyValueStoreARN>` + store + `</KeyValueStoreARN></KeyValueStoreAssociation></Items></KeyValueStoreAssociations></FunctionConfig>
			<FunctionMetadata><FunctionARN>arn:aws:cloudfront::123456789012:function/rewrite</FunctionARN></FunctionMetadata></FunctionSummary></Items></FunctionList>`
	}
	logs := func(endpoint string) string {
		return `<RealtimeLogConfigs><IsTruncated>false</IsTruncated><Items><member><ARN>arn:aws:cloudfront::123456789012:realtime-log-config/live</ARN><Name>live</Name><SamplingRate>50</SamplingRate>
			<Fields><Field>c-ip</Field></Fields><EndPoints><member><StreamType>Kinesis</StreamType>` + endpoint + `</member></EndPoints></member></Items></RealtimeLogConfigs>`
	}
	const role, stream = `<RoleARN>arn:aws:iam::123456789012:role/logs</RoleARN>`, `<StreamARN>arn:aws:kinesis:us-east-1:123456789012:stream/logs</StreamARN>`
	for name, tc := range map[string]struct{ kind, body string }{
		"events without a topic":       {"aws_backup_vault_notifications", `{"BackupVaultName":"archive",` + event + `}`},
		"topic without events":         {"aws_backup_vault_notifications", `{"BackupVaultName":"archive",` + topic + `}`},
		"no notification":              {"aws_backup_vault_notifications", `{"BackupVaultName":"archive"}`},
		"notification of another":      {"aws_backup_vault_notifications", `{"BackupVaultName":"other",` + topic + `,` + event + `}`},
		"policy of another vault":      {"aws_backup_vault_policy", `{"BackupVaultName":"other","Policy":"{\"Statement\":{\"Effect\":\"Deny\"}}"}`},
		"vault without a policy":       {"aws_backup_vault_policy", `{"BackupVaultName":"archive"}`},
		"analytics without the flag":   {"aws_s3_bucket_analytics_configuration", `<R/>`},
		"tiering without the flag":     {"aws_s3_bucket_intelligent_tiering_configuration", `<R/>`},
		"inventory without the flag":   {"aws_s3_bucket_inventory", `<R/>`},
		"metrics without the flag":     {"aws_s3_bucket_metric", `<R/>`},
		"flag without a token":         {"aws_s3_bucket_metric", `<R><IsTruncated>true</IsTruncated></R>`},
		"store of another account":     {"aws_cloudfront_function", function("arn:aws:cloudfront::210987654321:key-value-store/" + uuid)},
		"store of another partition":   {"aws_cloudfront_function", function("arn:aws-cn:cloudfront::123456789012:key-value-store/" + uuid)},
		"store of another service":     {"aws_cloudfront_function", function("arn:aws:s3::123456789012:key-value-store/" + uuid)},
		"store of a region":            {"aws_cloudfront_function", function("arn:aws:cloudfront:us-east-1:123456789012:key-value-store/" + uuid)},
		"another kind than a store":    {"aws_cloudfront_function", function("arn:aws:cloudfront::123456789012:function/" + uuid)},
		"bare store ID":                {"aws_cloudfront_function", function(uuid)},
		"group with an invalid key":    {"aws_cloudfront_key_group", `<KeyGroupList><Quantity>1</Quantity><Items><KeyGroupSummary><KeyGroup><Id>` + uuid + `</Id><KeyGroupConfig><Name>signers</Name><Items><PublicKey>x/y</PublicKey></Items></KeyGroupConfig></KeyGroup></KeyGroupSummary></Items></KeyGroupList>`},
		"key that is not PEM":          {"aws_cloudfront_public_key", `<PublicKeyList><Quantity>1</Quantity><Items><PublicKeySummary><Id>KSIGNEREXAMPLE</Id><Name>signer</Name><EncodedKey>private</EncodedKey></PublicKeySummary></Items></PublicKeyList>`},
		"logs without a stream":        {"aws_cloudfront_realtime_log_config", logs("")},
		"logs to an invalid stream":    {"aws_cloudfront_realtime_log_config", logs(`<KinesisStreamConfig>` + role + `<StreamARN>arn:aws-cn:kinesis:cn-north-1:123456789012:stream/logs</StreamARN></KinesisStreamConfig>`)},
		"logs without a role":          {"aws_cloudfront_realtime_log_config", logs(`<KinesisStreamConfig>` + stream + `</KinesisStreamConfig>`)},
		"resolver setting without VPC": {"aws_route53_resolver_config", `{"ResolverConfigs":[{"Id":"rslvr-rc-0123456789abcdef","OwnerId":"123456789012","AutodefinedReverse":"DISABLED"}]}`},
	} {
		if c := detail(t, tc.kind, tc.body); c.Status != inventory.Incomplete {
			t.Errorf("%s: %+v", name, c)
		}
	}
	if c := detail(t, "aws_cloudfront_realtime_log_config", logs(`<KinesisStreamConfig>`+role+stream+`</KinesisStreamConfig>`)); c.Status != inventory.Complete {
		t.Errorf("complete endpoint: %+v", c)
	}
}

// Identity Center creates, updates and deletes these providers.
func TestSAMLProviderOfIdentityCenter(t *testing.T) {
	provider := func(name string) string {
		return `<ListSAMLProvidersResponse><ListSAMLProvidersResult><SAMLProviderList><member><Arn>arn:aws:iam::123456789012:saml-provider/` + name + `</Arn></member></SAMLProviderList></ListSAMLProvidersResult></ListSAMLProvidersResponse>`
	}
	for name, want := range map[string]string{"AWSSSO_0123456789abcdef_DO_NOT_DELETE": "external", "corp": "account", "AWSSSOtest": "account"} {
		if c := detail(t, "aws_iam_saml_provider", provider(name)); len(c.Resources) != 1 || c.Resources[0].Ownership != want {
			t.Errorf("%s: %+v", name, c)
		}
	}
}

// Every destination that Lambda supports must show, or a change of it looks
// like no change. Lambda resets the status of a collection when the counts
// agree, so an unreadable destination must end the read.
func TestInvokeDestinations(t *testing.T) {
	const kind, scoped = "aws_lambda_function_event_invoke_config", ":us-east-1:123456789012:"
	scan := func(side, destination string) inventory.Collection {
		for _, tc := range settingCases() {
			if tc.kind == kind {
				tc.answers = slices.Clone(tc.answers)
				tc.answers[2][1] = `{"FunctionEventInvokeConfigs":[{"FunctionArn":"arn:aws:lambda` + scoped + `function:worker:$LATEST","DestinationConfig":{"` + side + `":{"Destination":"` + destination + `"}}}]}`
				return tc.scan(t, -1, "")
			}
		}
		t.Fatal(kind)
		return inventory.Collection{}
	}
	link := func(kind, id string) inventory.Link {
		return inventory.Link{Type: kind, ID: id, Account: "123456789012", Region: "us-east-1"}
	}
	for destination, tc := range map[string]struct {
		service string
		links   []inventory.Link
	}{
		"arn:aws:sns" + scoped + "orders":                     {"sns", []inventory.Link{link("aws_sns_topic", "arn:aws:sns"+scoped+"orders")}},
		"arn:aws:lambda" + scoped + "function:audit":          {"lambda", []inventory.Link{link("aws_lambda_function", "audit")}},
		"arn:aws:lambda" + scoped + "function:audit:live":     {"lambda", []inventory.Link{link("aws_lambda_alias", "arn:aws:lambda"+scoped+"function:audit:live"), link("aws_lambda_function", "audit")}},
		"arn:aws:lambda" + scoped + "function:audit:7":        {"lambda:7", []inventory.Link{link("aws_lambda_function", "audit")}},
		"arn:aws:lambda" + scoped + "function:audit:$LATEST":  {"lambda:$LATEST", []inventory.Link{link("aws_lambda_function", "audit")}},
		"arn:aws:events" + scoped + "event-bus/orders":        {"events", []inventory.Link{link("aws_cloudwatch_event_bus", "orders")}},
		"arn:aws:lambda:us-west-2:210987654321:function:peer": {"lambda", []inventory.Link{{Type: "aws_lambda_function", ID: "peer", Account: "210987654321", Region: "us-west-2"}}},
	} {
		for side, prefix := range map[string]string{"OnSuccess": "success", "OnFailure": "failure"} {
			c := scan(side, destination)
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Config[prefix+"_destination"] != tc.service {
				t.Errorf("%s %s: %+v", side, destination, c)
				continue
			}
			var links []inventory.Link
			for _, l := range c.Resources[0].Links {
				if l.Relation == prefix+"-destination" {
					l.Relation = ""
					links = append(links, l)
				}
			}
			slices.SortFunc(links, func(a, b inventory.Link) int { return strings.Compare(a.Type, b.Type) })
			if !slices.Equal(links, tc.links) {
				t.Errorf("%s %s: %+v", side, destination, links)
			}
		}
	}
	// A queue link has its URL. A bucket ARN names no account and no region.
	if c := scan("OnFailure", "arn:aws:sqs"+scoped+"dead"); c.Status != inventory.Complete || len(c.Resources[0].Links) != 2 || c.Resources[0].Config["failure_destination"] != "sqs" {
		t.Errorf("queue: %+v", c)
	}
	bucket := inventory.Link{Relation: "failure-destination", Type: "aws_s3_bucket", ID: "failed-events", Inferred: true}
	if c := scan("OnFailure", "arn:aws:s3:::failed-events"); c.Status != inventory.Complete || !slices.Contains(c.Resources[0].Links, bucket) || c.Resources[0].Config["failure_destination"] != "s3" {
		t.Errorf("bucket: %+v", c)
	}
	for _, tc := range [][2]string{
		{"OnSuccess", "arn:aws:s3:::failed-events"}, {"OnFailure", "arn:aws:s3:::failed-events/prefix"}, {"OnFailure", "arn:aws-cn:s3:::failed-events"}, {"OnFailure", "audit"},
		{"OnSuccess", "arn:aws:lambda" + scoped + "layer:audit"}, {"OnSuccess", "arn:aws:lambda" + scoped + "function:audit:live:next"}, {"OnSuccess", "arn:aws:events" + scoped + "rule/orders"},
		{"OnSuccess", "arn:aws-cn:lambda:cn-north-1:123456789012:function:audit"}, {"OnSuccess", "arn:aws:states" + scoped + "stateMachine:orders"},
	} {
		if c := scan(tc[0], tc[1]); c.Status != inventory.Incomplete {
			t.Errorf("%s %s: %+v", tc[0], tc[1], c)
		}
	}
}

// Any text can be the key of an error page, also the one that means no value.
func TestWebsiteWithTheMarkerAsAKey(t *testing.T) {
	seen := map[string]string{}
	for name, page := range map[string]string{
		"none": "", "marker": "<ErrorDocument><Key>(not set)</Key></ErrorDocument>", "quoted marker": `<ErrorDocument><Key>"(not set)"</Key></ErrorDocument>`, "plain": "<ErrorDocument><Key>404.html</Key></ErrorDocument>",
	} {
		c := detail(t, "aws_s3_bucket_website_configuration", `<WebsiteConfiguration><IndexDocument><Suffix>index.html</Suffix></IndexDocument>`+page+`</WebsiteConfiguration>`)
		if c.Status != inventory.Complete || len(c.Resources) != 1 {
			t.Fatalf("%s: %+v", name, c)
		}
		value := c.Resources[0].Config["error_document"]
		if other, ok := seen[value]; ok {
			t.Errorf("%s and %s are both %q", name, other, value)
		}
		seen[value] = name
	}
	if seen[inventory.NotSet] != "none" || seen["404.html"] != "plain" {
		t.Errorf("%v", seen)
	}
}

// A distribution that only serves tenants has another Terraform type, but the
// same kind of subscription.
func TestMonitoringOfTenantDistributions(t *testing.T) {
	for _, tc := range settingCases() {
		if tc.kind != "aws_cloudfront_monitoring_subscription" {
			continue
		}
		tc.answers[1][1] = strings.Replace(tc.answers[1][1], "<Status>Deployed</Status>", "<Status>Deployed</Status><ConnectionMode>tenant-only</ConnectionMode>", 1)
		if c := tc.scan(t, -1, ""); c.Status != inventory.Complete || len(c.Resources) != 1 || len(c.Resources[0].Links) != 0 {
			t.Errorf("%+v", c)
		}
	}
}

// Every ID and ARN in an answer must fit the object that was asked for, also if
// the answer then says that there is nothing.
func TestSettingsOfAnotherObject(t *testing.T) {
	const (
		scoped = ":us-east-1:123456789012:"
		rules  = "rslvr-frg-0123456789abcdef"
		lists  = "rslvr-fdl-0123456789abcdef"
		table  = "tgw-ptb-01234567"
		vault  = "arn:aws:backup" + scoped + "backup-vault:archive"
	)
	edit := func(kind string, answer int, pairs ...string) settingCase {
		t.Helper()
		for _, tc := range settingCases() {
			if tc.kind == kind {
				tc.answers = slices.Clone(tc.answers)
				changed := strings.NewReplacer(pairs...).Replace(tc.answers[answer][1])
				if changed == tc.answers[answer][1] {
					t.Fatalf("%s: nothing to replace by %q", kind, pairs)
				}
				tc.answers[answer][1] = changed
				return tc
			}
		}
		t.Fatalf("no case for %s", kind)
		return settingCase{}
	}
	const monitoring, distribution = "aws_cloudfront_monitoring_subscription", "arn:aws:cloudfront::123456789012:distribution/E2EXAMPLE1"
	vaultARN := func(raw string) settingCase { return edit("aws_backup_vault_policy", 1, vault, raw) }
	for name, tc := range map[string]settingCase{
		"distribution of another partition": edit(monitoring, 1, distribution, "arn:aws-cn:cloudfront::123456789012:distribution/E2EXAMPLE1"),
		"ARN of another distribution":       edit(monitoring, 1, distribution, distribution+"0"),
		"distribution without an ARN":       edit(monitoring, 1, "<ARN>"+distribution+"</ARN>", ""),
		"repeated distribution":             edit(monitoring, 1, "<Items><DistributionSummary>", "<Items><DistributionSummary><Id>E2EXAMPLE1</Id><ARN>"+distribution+"</ARN></DistributionSummary><DistributionSummary>"),
		"vault of another account":          vaultARN("arn:aws:backup:us-east-1:210987654321:backup-vault:archive"),
		"vault of another region":           vaultARN("arn:aws:backup:us-west-2:123456789012:backup-vault:archive"),
		"ARN of another vault":              vaultARN(vault + "2"),
		"notifications of another account":  edit("aws_backup_vault_notifications", 1, vault, "arn:aws:backup:us-east-1:210987654321:backup-vault:archive"),
	} {
		// The parent is wrong, and it has no such setting.
		if c := tc.scan(t, 0, tc.absent); c.Status != inventory.Incomplete || len(c.Resources) != 0 {
			t.Errorf("%s: %+v", name, c)
		}
	}
	for name, tc := range map[string]settingCase{
		"policy of another account":       edit("aws_backup_vault_policy", 0, `"BackupVaultName":"archive"`, `"BackupVaultName":"archive","BackupVaultArn":"arn:aws:backup:us-east-1:210987654321:backup-vault:archive"`),
		"policy of another region":        edit("aws_backup_vault_policy", 0, `"BackupVaultName":"archive"`, `"BackupVaultName":"archive","BackupVaultArn":"arn:aws:backup:us-west-2:123456789012:backup-vault:archive"`),
		"notification of another account": edit("aws_backup_vault_notifications", 0, `"BackupVaultName":"archive"`, `"BackupVaultName":"archive","BackupVaultArn":"arn:aws:backup:us-east-1:210987654321:backup-vault:archive"`),
		"notification of another region":  edit("aws_backup_vault_notifications", 0, `"BackupVaultName":"archive"`, `"BackupVaultName":"archive","BackupVaultArn":"arn:aws:backup:us-west-2:123456789012:backup-vault:archive"`),
		"log role of another partition":   edit("aws_cloudfront_realtime_log_config", 0, "arn:aws:iam::", "arn:aws-cn:iam::"),
		"log role with a region":          edit("aws_cloudfront_realtime_log_config", 0, "arn:aws:iam::", "arn:aws:iam:us-east-1:"),
		"bucket with another ARN":         edit("aws_s3_bucket_metric", 1, "<Name>logs</Name>", "<Name>logs</Name><BucketArn>arn:aws:s3:::other</BucketArn>"),

		"domain list of another partition":  edit("aws_route53_resolver_firewall_domain_list", 1, "arn:aws:", "arn:aws-cn:"),
		"details with another ARN":          edit("aws_route53_resolver_firewall_domain_list", 0, `"Status"`, `"Arn":"arn:aws:route53resolver`+scoped+`firewall-domain-list/rslvr-fdl-ffffffffffffffff","Status"`),
		"details of a managed list":         edit("aws_route53_resolver_firewall_domain_list", 0, `"Status"`, `"ManagedOwnerName":"Route 53 Resolver DNS Firewall","Status"`),
		"group ARN of another account":      edit("aws_route53_resolver_firewall_rule", 1, `{"Id":"`+rules+`"`, `{"Id":"`+rules+`","Arn":"arn:aws:route53resolver:us-east-1:210987654321:firewall-rule-group/`+rules+`"`),
		"rule with two identifiers":         edit("aws_route53_resolver_firewall_rule", 0, `"Name"`, `"FirewallThreatProtectionId":"rslvr-ftp-0123456789abcdef","Name"`),
		"rule with a group as list":         edit("aws_route53_resolver_firewall_rule", 0, `"FirewallDomainListId":"`+lists, `"FirewallDomainListId":"`+rules),
		"disabled validation without a VPC": edit("aws_route53_resolver_dnssec_config", 0, `"ValidationStatus":"ENABLED"`, `"ValidationStatus":"DISABLED"`, `"ResourceId":"vpc-01234567"`, `"ResourceId":"other"`),
		"disabled validation without an ID": edit("aws_route53_resolver_dnssec_config", 0, `"ValidationStatus":"ENABLED"`, `"ValidationStatus":"DISABLED"`, `"Id":"rdsc-0123456789abcdef"`, `"Id":"other"`),

		"table of an invalid gateway":      edit("aws_ec2_transit_gateway_policy_table", 0, "tgw-0123456789abcdef0", "tgw/other"),
		"ended association of another":     edit("aws_ec2_transit_gateway_policy_table_association", 0, table, "tgw-ptb-76543210", "<state>associated", "<state>disassociated"),
		"invalid owner of the prefix list": edit("aws_ec2_transit_gateway_prefix_list_reference", 0, "<prefixListOwnerId>123456789012", "<prefixListOwnerId>1234"),

		"proxy of another account":     edit("aws_db_proxy_default_target_group", 1, "<DBProxyName>orders</DBProxyName>", "<DBProxyName>orders</DBProxyName><DBProxyArn>arn:aws:rds:us-east-1:210987654321:db-proxy:prx-1</DBProxyArn>"),
		"another group of a proxy":     edit("aws_db_proxy_default_target_group", 0, "<TargetGroups>", "<TargetGroups><member><DBProxyName>other</DBProxyName><IsDefault>true</IsDefault></member>"),
		"two default groups":           edit("aws_db_proxy_default_target_group", 0, "<TargetGroups>", "<TargetGroups><member><DBProxyName>orders</DBProxyName><IsDefault>true</IsDefault></member>"),
		"target group of another type": edit("aws_db_proxy_default_target_group", 0, "target-group:prx-tg-1", "db-proxy:prx-1"),
	} {
		if c := tc.scan(t, -1, ""); c.Status != inventory.Incomplete {
			t.Errorf("%s: %+v", name, c)
		}
	}
	// The right ARN changes nothing, and neither does an advanced rule.
	for name, tc := range map[string]settingCase{
		"policy":       edit("aws_backup_vault_policy", 0, `"BackupVaultName":"archive"`, `"BackupVaultName":"archive","BackupVaultArn":"`+vault+`"`),
		"notification": edit("aws_backup_vault_notifications", 0, `"BackupVaultName":"archive"`, `"BackupVaultName":"archive","BackupVaultArn":"`+vault+`"`),
		"bucket":       edit("aws_s3_bucket_metric", 1, "<Name>logs</Name>", "<Name>logs</Name><BucketArn>arn:aws:s3:::logs</BucketArn>"),
		"domain list":  edit("aws_route53_resolver_firewall_domain_list", 0, `"Status"`, `"Arn":"arn:aws:route53resolver`+scoped+`firewall-domain-list/`+lists+`","Status"`),
		"rule group":   edit("aws_route53_resolver_firewall_rule", 1, `{"Id":"`+rules+`"`, `{"Id":"`+rules+`","Arn":"arn:aws:route53resolver`+scoped+`firewall-rule-group/`+rules+`"`),
		"rule":         edit("aws_route53_resolver_firewall_rule", 0, `"FirewallDomainListId":"`+lists+`"`, `"FirewallThreatProtectionId":"rslvr-ftp-0123456789abcdef","DnsThreatProtection":"DGA","ConfidenceThreshold":"HIGH"`),
		"proxy":        edit("aws_db_proxy_default_target_group", 1, "<DBProxyName>orders</DBProxyName>", "<DBProxyName>orders</DBProxyName><DBProxyArn>arn:aws:rds"+scoped+"db-proxy:prx-1</DBProxyArn>"),
		"prefix list":  edit("aws_ec2_transit_gateway_prefix_list_reference", 0, "<prefixListOwnerId>123456789012", "<prefixListOwnerId>AWS"),
	} {
		if c := tc.scan(t, -1, ""); c.Status != inventory.Complete || len(c.Resources) != 1 {
			t.Errorf("%s: %+v", name, c)
		}
	}
	disabled := edit("aws_route53_resolver_dnssec_config", 0, `"ValidationStatus":"ENABLED"`, `"ValidationStatus":"DISABLED"`)
	if c := disabled.scan(t, -1, ""); c.Status != inventory.Complete || len(c.Resources) != 0 {
		t.Errorf("disabled validation: %+v", c)
	}
}
