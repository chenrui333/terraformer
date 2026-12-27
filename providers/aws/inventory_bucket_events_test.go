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

func bucketSettingScan(t *testing.T, kind string, status int, body string) inventory.Collection {
	t.Helper()
	query := map[string]string{"aws_s3_bucket_notification": "notification", "aws_s3_bucket_logging": "logging", "aws_s3_bucket_cors_configuration": "cors", "aws_s3_bucket_object_lock_configuration": "object-lock"}[kind]
	return dataScan(t, kind, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("bucket-region") != "" {
			return s3DiscoveryPage(inventoryBucketXML, "")
		}
		if r.Method != http.MethodGet || !r.URL.Query().Has(query) || r.Header.Get("X-Amz-Expected-Bucket-Owner") != "123456789012" {
			t.Fatal("unscoped or unselected detail read", r.URL)
		}
		return discoveryXML(status, body)
	})
}

func TestInventoryBucketSettingFields(t *testing.T) {
	const none = inventory.NotSet
	const queue = `<QueueConfiguration><Id>private-response</Id><Queue>arn:aws:sqs:us-east-1:123456789012:jobs</Queue><Event>s3:ObjectCreated:*</Event><Filter><S3Key><FilterRule><Name>prefix</Name><Value>private-response</Value></FilterRule></S3Key></Filter></QueueConfiguration>`
	type fields = map[string]string
	for _, tc := range []struct {
		kind, element string
		rows          []fieldRow
	}{
		{"aws_s3_bucket_notification", "NotificationConfiguration", []fieldRow{
			{queue + `<EventBridgeConfiguration/>`, fields{"queue_count": "1", "topic_count": "0", "lambda_function_count": "0", "events": "s3:ObjectCreated:*", "eventbridge": "true"}},
			{`<TopicConfiguration><Topic>arn:aws:sns:us-east-1:222222222222:uploads</Topic><Event>s3:ObjectRemoved:*</Event><Event>s3:ObjectCreated:Put</Event></TopicConfiguration><CloudFunctionConfiguration><CloudFunction>arn:aws:lambda:us-east-1:123456789012:function:resize:live</CloudFunction><Event>s3:ObjectCreated:Put</Event></CloudFunctionConfiguration>`,
				fields{"queue_count": "0", "topic_count": "1", "lambda_function_count": "1", "events": "s3:ObjectCreated:Put,s3:ObjectRemoved:*", "eventbridge": "false"}},
			{`<EventBridgeConfiguration/>`, fields{"queue_count": "0", "events": none}},
		}},
		{"aws_s3_bucket_logging", "BucketLoggingStatus", []fieldRow{
			{`<LoggingEnabled><TargetBucket>access-logs</TargetBucket><TargetPrefix>private-response</TargetPrefix><TargetGrants><Grant><Permission>READ</Permission></Grant></TargetGrants><TargetObjectKeyFormat><PartitionedPrefix><PartitionDateSource>EventTime</PartitionDateSource></PartitionedPrefix></TargetObjectKeyFormat></LoggingEnabled>`,
				fields{"target_object_key_format": "partitioned:EventTime", "target_grant_count": "1"}},
			{`<LoggingEnabled><TargetBucket>access-logs</TargetBucket><TargetPrefix/><TargetObjectKeyFormat><SimplePrefix/></TargetObjectKeyFormat></LoggingEnabled>`, fields{"target_object_key_format": "simple", "target_grant_count": "0"}},
			{`<LoggingEnabled><TargetBucket>access-logs</TargetBucket></LoggingEnabled>`, fields{"target_object_key_format": none}},
			{`<LoggingEnabled><TargetBucket>access-logs</TargetBucket><TargetObjectKeyFormat><PartitionedPrefix/></TargetObjectKeyFormat></LoggingEnabled>`, fields{"target_object_key_format": ""}},
		}},
		{"aws_s3_bucket_cors_configuration", "CORSConfiguration", []fieldRow{
			{`<CORSRule><AllowedMethod>PUT</AllowedMethod><AllowedMethod>GET</AllowedMethod><AllowedOrigin>https://private-response</AllowedOrigin><AllowedHeader>private-response</AllowedHeader></CORSRule><CORSRule><AllowedMethod>GET</AllowedMethod><AllowedOrigin>*</AllowedOrigin></CORSRule>`,
				fields{"rule_count": "2", "allowed_methods": "GET,PUT", "any_origin": "true"}},
			{`<CORSRule><AllowedMethod>GET</AllowedMethod><AllowedOrigin>https://*.private-response</AllowedOrigin></CORSRule>`, fields{"rule_count": "1", "allowed_methods": "GET", "any_origin": "false"}},
		}},
		{"aws_s3_bucket_object_lock_configuration", "ObjectLockConfiguration", []fieldRow{
			{`<ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>GOVERNANCE</Mode><Days>30</Days></DefaultRetention></Rule>`, fields{"default_retention_mode": "GOVERNANCE", "default_retention_days": "30", "default_retention_years": none}},
			{`<ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Years>1</Years></DefaultRetention></Rule>`, fields{"default_retention_mode": "COMPLIANCE", "default_retention_days": none, "default_retention_years": "1"}},
			{`<ObjectLockEnabled>Enabled</ObjectLockEnabled>`, fields{"default_retention_mode": none, "default_retention_days": none, "default_retention_years": none}},
			{`<ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule/>`, fields{"default_retention_mode": "", "default_retention_days": "", "default_retention_years": ""}},
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			checkFieldRows(t, tc.kind, tc.rows, func(body string) inventory.Collection {
				c := bucketSettingScan(t, tc.kind, 200, "<"+tc.element+">"+body+"</"+tc.element+">")
				if len(c.Resources) == 1 && (c.Resources[0].Ownership != "unknown" || !slices.Contains(c.Resources[0].Links, inventory.Link{Type: "aws_s3_bucket", Relation: "bucket", ID: "audit-bucket"})) {
					t.Fatal(c)
				}
				return c
			})
		})
	}
}

// A setting is absent only if S3 says so for this bucket.
func TestInventoryBucketSettingAbsence(t *testing.T) {
	for _, tc := range []struct {
		kind, body, absent string
		status             int
	}{
		{"aws_s3_bucket_notification", `<NotificationConfiguration/>`, inventory.Complete, 200},
		{"aws_s3_bucket_logging", `<BucketLoggingStatus/>`, inventory.Complete, 200},
		{"aws_s3_bucket_logging", `<BucketLoggingStatus><LoggingEnabled/></BucketLoggingStatus>`, inventory.Incomplete, 200},
		{"aws_s3_bucket_cors_configuration", `<Error><Code>NoSuchCORSConfiguration</Code></Error>`, inventory.Complete, 404},
		{"aws_s3_bucket_cors_configuration", `<CORSConfiguration/>`, inventory.Incomplete, 200},
		{"aws_s3_bucket_object_lock_configuration", `<Error><Code>ObjectLockConfigurationNotFoundError</Code></Error>`, inventory.Complete, 404},
		{"aws_s3_bucket_object_lock_configuration", `<ObjectLockConfiguration/>`, inventory.Incomplete, 200},
		{"aws_s3_bucket_object_lock_configuration", `<Error><Code>NoSuchBucket</Code></Error>`, inventory.Incomplete, 404},
		{"aws_s3_bucket_notification", `<Error><Code>AccessDenied</Code><Message>private-response</Message></Error>`, inventory.Incomplete, 403},
	} {
		if c := bucketSettingScan(t, tc.kind, tc.status, tc.body); c.Status != tc.absent || len(c.Resources) != 0 {
			t.Errorf("%s %s: %+v", tc.kind, tc.body, c)
		}
	}
}

func TestInventoryBucketDeliveryLinks(t *testing.T) {
	c := bucketSettingScan(t, "aws_s3_bucket_notification", 200, `<NotificationConfiguration>
<QueueConfiguration><Queue>arn:aws:sqs:us-east-1:222222222222:jobs</Queue></QueueConfiguration>
<TopicConfiguration><Topic>arn:aws:sns:us-east-1:123456789012:uploads</Topic></TopicConfiguration>
<CloudFunctionConfiguration><CloudFunction>arn:aws:lambda:us-east-1:123456789012:function:resize:live</CloudFunction></CloudFunctionConfiguration></NotificationConfiguration>`)
	if c.Status != inventory.Complete || len(c.Resources) != 1 {
		t.Fatal(c)
	}
	for _, want := range []inventory.Link{
		{Relation: "queue", Type: "aws_sqs_queue", ID: "arn:aws:sqs:us-east-1:222222222222:jobs", Account: "222222222222", Region: "us-east-1"},
		{Relation: "topic", Type: "aws_sns_topic", ID: "arn:aws:sns:us-east-1:123456789012:uploads", Account: "123456789012", Region: "us-east-1"},
		{Relation: "function", Type: "aws_lambda_function", ID: "resize", Account: "123456789012", Region: "us-east-1"},
	} {
		if !slices.Contains(c.Resources[0].Links, want) {
			t.Errorf("missing %+v in %+v", want, c.Resources[0].Links)
		}
	}
	c = bucketSettingScan(t, "aws_s3_bucket_notification", 200, `<NotificationConfiguration><QueueConfiguration><Queue>private-response</Queue></QueueConfiguration></NotificationConfiguration>`)
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || len(c.Resources[0].Links) != 1 {
		t.Error(c)
	}
	c = bucketSettingScan(t, "aws_s3_bucket_logging", 200, `<BucketLoggingStatus><LoggingEnabled><TargetBucket>access-logs</TargetBucket></LoggingEnabled></BucketLoggingStatus>`)
	if len(c.Resources) != 1 || !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "target", Type: "aws_s3_bucket", ID: "access-logs"}) {
		t.Error(c)
	}
}

func accessPointScan(t *testing.T, list, detail string) inventory.Collection {
	t.Helper()
	return dataScan(t, "aws_s3_access_point", func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("X-Amz-Account-Id") != "123456789012" {
			t.Fatal("unscoped read")
		}
		if r.URL.Path == "/v20180820/accesspoint" {
			return discoveryXML(200, "<ListAccessPointsResult><AccessPointList>"+list+"</AccessPointList></ListAccessPointsResult>")
		}
		if !strings.HasPrefix(r.URL.Path, "/v20180820/accesspoint/") || strings.HasSuffix(r.URL.Path, "/policy") {
			t.Fatal("unexpected read", r.URL)
		}
		if detail == "" {
			return discoveryXML(403, groupDeny)
		}
		return discoveryXML(200, "<GetAccessPointResult><Name>"+arnLastSegment(r.URL.Path, "/")+"</Name><Endpoints><entry><key>ipv4</key><value>private-response</value></entry></Endpoints>"+detail+"</GetAccessPointResult>")
	})
}

func accessPoint(name, rest string) string {
	return "<AccessPoint><Name>" + name + "</Name><AccessPointArn>arn:aws:s3:us-east-1:123456789012:accesspoint/" + name + "</AccessPointArn><Alias>private-response</Alias><Bucket>audit-bucket</Bucket>" + rest + "</AccessPoint>"
}

func TestInventoryAccessPoints(t *testing.T) {
	block := func(v string) string {
		return "<PublicAccessBlockConfiguration><BlockPublicAcls>" + v + "</BlockPublicAcls><IgnorePublicAcls>" + v + "</IgnorePublicAcls><BlockPublicPolicy>" + v + "</BlockPublicPolicy><RestrictPublicBuckets>" + v + "</RestrictPublicBuckets></PublicAccessBlockConfiguration>"
	}
	blocks := func(v string) map[string]string {
		return map[string]string{"block_public_acls": v, "ignore_public_acls": v, "block_public_policy": v, "restrict_public_buckets": v}
	}
	first, second := blocks("true"), blocks("false")
	first["network_origin"], first["cross_account_bucket"] = "VPC", "true"
	second["network_origin"], second["cross_account_bucket"] = "Internet", "false"
	checkFieldRows(t, "aws_s3_access_point", []fieldRow{
		{accessPoint("app", `<NetworkOrigin>VPC</NetworkOrigin><BucketAccountId>222222222222</BucketAccountId>`) + "|" + block("true"), first},
		{accessPoint("app", `<NetworkOrigin>Internet</NetworkOrigin><BucketAccountId>123456789012</BucketAccountId>`) + "|" + block("false"), second},
		{accessPoint("app", `<BucketAccountId>123456789012</BucketAccountId>`) + "|<PublicAccessBlockConfiguration/>", map[string]string{"network_origin": "", "block_public_acls": ""}},
	}, func(body string) inventory.Collection {
		list, detail, _ := strings.Cut(body, "|")
		return accessPointScan(t, list, detail)
	})

	c := accessPointScan(t, accessPoint("app", `<VpcConfiguration><VpcId>vpc-12345678</VpcId></VpcConfiguration><BucketAccountId>222222222222</BucketAccountId>`), block("true"))
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != "123456789012:app" || c.Resources[0].Ownership != "account" ||
		!slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "bucket", Type: "aws_s3_bucket", ID: "audit-bucket", Account: "222222222222"}) ||
		!slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "vpc", Type: "aws_vpc", ID: "vpc-12345678", Inferred: true}) {
		t.Fatal(c)
	}
	// Denied details keep every listed access point.
	c = accessPointScan(t, accessPoint("app", `<BucketAccountId>123456789012</BucketAccountId>`)+accessPoint("web", `<BucketAccountId>123456789012</BucketAccountId>`), "")
	if c.Status != inventory.Incomplete || len(c.Resources) != 2 || c.Permission != "" {
		t.Error(c)
	}
	// A foreign ARN, a repeated name or an unknown bucket account is not proof.
	foreign := strings.Replace(accessPoint("other", ""), "123456789012", "222222222222", 1)
	c = accessPointScan(t, foreign+accessPoint("app", "")+accessPoint("app", ""), block("true"))
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].Config["cross_account_bucket"] != "" {
		t.Error(c)
	}
}
