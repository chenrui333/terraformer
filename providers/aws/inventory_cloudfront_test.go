// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	edgeRequest     = "11111111-1111-4111-8111-111111111111"
	edgeHeaders     = "22222222-2222-4222-8222-222222222222"
	edgePolicy      = "aaaaaaaa-1111-2222-3333-bbbbbbbbbbbb"
	edgeManaged     = "658327ea-f89d-4fab-a63d-7e88639e58f6"
	edgeCertificate = "arn:aws:acm:us-east-1:123456789012:certificate/" + identityKeyID
	edgeWebACL      = "arn:aws:wafv2:us-east-1:123456789012:global/webacl/edge/" + identityKeyID
)

// edgeScan writes and reads back a version 2 global snapshot, so every row
// also has to satisfy the partition rules that consumers apply.
func edgeScan(t *testing.T, kind, region string, handle discoveryHTTPClient) inventory.Collection {
	t.Helper()
	partition := inventory.AWSPartition(region)
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, strings.Replace(inventoryIdentity, "arn:aws:", "arn:"+partition+":", 1))
		}
		return handle(r)
	})
	cfg.Region = region
	s, err := scanInventoryVersion(t.Context(), cfg, "global", []string{kind}, inventory.Version2, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(s)
	if err != nil || bytes.Contains(data, []byte("not-for-output")) {
		t.Fatalf("unsafe inventory output: %s", data)
	}
	if s, err = inventory.Read(bytes.NewReader(data)); err != nil || s.Region != "global" || s.Provenance.Partition != partition {
		t.Fatalf("snapshot cannot be read back: %v", err)
	}
	spec, _ := inventory.Lookup(kind)
	for _, r := range s.Collections[0].Resources {
		if !spec.StateID.MatchString(r.ID) {
			t.Errorf("%s does not match state", r.ID)
		}
		for field := range r.Config {
			if !slices.Contains(spec.Fields, field) {
				t.Errorf("undeclared field %s", field)
			}
		}
	}
	return s.Collections[0]
}

func edgeList(kind, marker string, items ...string) string {
	list := map[string][2]string{
		"aws_cloudfront_distribution":            {"DistributionList", "DistributionSummary"},
		"aws_cloudfront_origin_access_control":   {"OriginAccessControlList", "OriginAccessControlSummary"},
		"aws_cloudfront_cache_policy":            {"CachePolicyList", "CachePolicySummary"},
		"aws_cloudfront_origin_request_policy":   {"OriginRequestPolicyList", "OriginRequestPolicySummary"},
		"aws_cloudfront_response_headers_policy": {"ResponseHeadersPolicyList", "ResponseHeadersPolicySummary"},
	}[kind]
	body := fmt.Sprintf("<Quantity>%d</Quantity>", len(items))
	if !strings.HasSuffix(kind, "_policy") {
		body += fmt.Sprintf("<IsTruncated>%t</IsTruncated>", marker != "")
	}
	if marker != "" {
		body += "<NextMarker>" + marker + "</NextMarker>"
	}
	if len(items) != 0 {
		body += "<Items><" + list[1] + ">" + strings.Join(items, "</"+list[1]+"><"+list[1]+">") + "</" + list[1] + "></Items>"
	}
	return "<" + list[0] + ">" + body + "</" + list[0] + ">"
}

// edgeDistribution plants a marker in the parts of a listing that inventory
// must never copy.
func edgeDistribution(id string, replace ...string) string {
	return strings.NewReplacer(replace...).Replace(`<Id>` + id + `</Id><ARN>arn:aws:cloudfront::123456789012:distribution/` + id + `</ARN>
		<Status>Deployed</Status><DomainName>not-for-output.cloudfront.net</DomainName><Comment>not-for-output</Comment>
		<Aliases><Quantity>1</Quantity><Items><CNAME>not-for-output.example</CNAME></Items></Aliases>
		<Origins><Quantity>1</Quantity><Items><Origin><Id>not-for-output</Id><DomainName>not-for-output.example</DomainName><OriginPath>/not-for-output</OriginPath>
			<CustomHeaders><Quantity>1</Quantity><Items><OriginCustomHeader><HeaderName>X-Origin-Verify</HeaderName><HeaderValue>not-for-output</HeaderValue></OriginCustomHeader></Items></CustomHeaders>
			<OriginAccessControlId>E327GJI25M56DG</OriginAccessControlId></Origin></Items></Origins>
		<DefaultCacheBehavior><TargetOriginId>not-for-output</TargetOriginId><CachePolicyId>` + edgeManaged + `</CachePolicyId>
			<OriginRequestPolicyId>` + edgeRequest + `</OriginRequestPolicyId><ResponseHeadersPolicyId>` + edgeHeaders + `</ResponseHeadersPolicyId>
			<TrustedSigners><Enabled>true</Enabled><Quantity>1</Quantity><Items><AwsAccountNumber>not-for-output</AwsAccountNumber></Items></TrustedSigners>
			<TrustedKeyGroups><Enabled>true</Enabled><Quantity>1</Quantity><Items><KeyGroup>not-for-output</KeyGroup></Items></TrustedKeyGroups></DefaultCacheBehavior>
		<CacheBehaviors><Quantity>1</Quantity><Items><CacheBehavior><PathPattern>/not-for-output/*</PathPattern><CachePolicyId>` + edgePolicy + `</CachePolicyId></CacheBehavior></Items></CacheBehaviors>
		<ViewerCertificate><ACMCertificateArn>` + edgeCertificate + `</ACMCertificateArn><Certificate>not-for-output</Certificate></ViewerCertificate>
		<PriceClass>PriceClass_100</PriceClass><Enabled>true</Enabled><WebACLId>` + edgeWebACL + `</WebACLId>
		<HttpVersion>http2and3</HttpVersion><IsIPV6Enabled>false</IsIPV6Enabled><Staging>false</Staging>`)
}

func TestInventoryDistributions(t *testing.T) {
	const kind = "aws_cloudfront_distribution"
	c := edgeScan(t, kind, "us-west-2", func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "cloudfront.amazonaws.com" || r.URL.Path != "/2020-05-31/distribution" {
			t.Fatal(r.URL)
		}
		if r.URL.Query().Get("Marker") == "" {
			return discoveryXML(200, edgeList(kind, "next", edgeDistribution("E1"),
				`<Id>ETENANT</Id><ConnectionMode>tenant-only</ConnectionMode>`))
		}
		return discoveryXML(200, edgeList(kind, "",
			edgeDistribution("E2", edgeWebACL, "", edgeCertificate, "", "E327GJI25M56DG", ""),
			edgeDistribution("E3", "<WebACLId>"+edgeWebACL+"</WebACLId>", "", "<Staging>false</Staging>", ""),
			edgeDistribution("E4", "::123456789012:", "::222222222222:")))
	})
	if c.Status != inventory.Complete || len(c.Resources) != 4 {
		t.Fatal(c)
	}
	r := c.Resources[0]
	if r.ID != "E1" || r.Ownership != "account" || !slices.Equal(r.Links, []inventory.Link{
		{Relation: "cache_policy", Type: "aws_cloudfront_cache_policy", ID: edgeManaged, Region: "global"},
		{Relation: "cache_policy", Type: "aws_cloudfront_cache_policy", ID: edgePolicy, Region: "global"},
		{Relation: "origin_access_control", Type: "aws_cloudfront_origin_access_control", ID: "E327GJI25M56DG", Region: "global"},
		{Relation: "origin_request_policy", Type: "aws_cloudfront_origin_request_policy", ID: edgeRequest, Region: "global"},
		{Relation: "response_headers_policy", Type: "aws_cloudfront_response_headers_policy", ID: edgeHeaders, Region: "global"},
		{Relation: "viewer_certificate", Type: "aws_acm_certificate", ID: edgeCertificate, Account: "123456789012", Region: "us-east-1"},
	}) {
		t.Fatal(r)
	}
	checkOptional(t, r, map[string]string{"status": "Deployed", "enabled": "true", "price_class": "PriceClass_100", "http_version": "http2and3",
		"is_ipv6_enabled": "false", "staging": "false", "web_acl_name": "edge"})
	checkOptional(t, c.Resources[1], map[string]string{"web_acl_name": inventory.NotSet})
	if len(c.Resources[1].Links) != 4 {
		t.Error("linked an empty reference")
	}
	checkOptional(t, c.Resources[2], map[string]string{"web_acl_name": "", "staging": ""})
	if r := c.Resources[3]; r.Ownership != "external" || r.OwnerAccount != "222222222222" {
		t.Error(r)
	}
}

// A foreign ARN has to cost the scan its completeness, not its snapshot.
func TestInventoryDistributionPartition(t *testing.T) {
	const kind = "aws_cloudfront_distribution"
	china := []string{"arn:aws:", "arn:aws-cn:", ":us-east-1:", ":cn-northwest-1:"}
	for _, tc := range []struct {
		name, body, status string
		resources, links   int
		acl                string
	}{
		{"matching", edgeDistribution("E1", china...), inventory.Complete, 1, 6, "edge"},
		{"distribution", edgeDistribution("E1"), inventory.Incomplete, 0, 0, ""},
		{"references", edgeDistribution("E1", "arn:aws:cloudfront:", "arn:aws-cn:cloudfront:"), inventory.Incomplete, 1, 5, ""},
		{"reference regions", edgeDistribution("E1", "arn:aws:", "arn:aws-cn:"), inventory.Incomplete, 1, 5, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := edgeScan(t, kind, "cn-north-1", func(r *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(r.URL.Host, ".amazonaws.com.cn") {
					t.Fatal(r.URL)
				}
				return discoveryXML(200, edgeList(kind, "", tc.body))
			})
			if c.Status != tc.status || len(c.Resources) != tc.resources {
				t.Fatal(c)
			}
			if tc.resources != 0 {
				checkOptional(t, c.Resources[0], map[string]string{"web_acl_name": tc.acl, "enabled": "true"})
				if len(c.Resources[0].Links) != tc.links {
					t.Fatal(c.Resources[0].Links)
				}
			}
		})
	}
}

// A distribution whose references were cut short stays visible, but the
// collection must not claim to know all of them.
func TestInventoryDistributionPartialReferences(t *testing.T) {
	const kind = "aws_cloudfront_distribution"
	for name, replace := range map[string][]string{
		"origins":         {"<Origins><Quantity>1<", "<Origins><Quantity>2<"},
		"cache behaviors": {"<CacheBehaviors><Quantity>1<", "<CacheBehaviors><Quantity>2<"},
		"certificate":     {"ViewerCertificate>", "Unknown>"},
		"cache policy ID": {edgePolicy, "unknown"},
		"request policy":  {edgeRequest, "unknown"},
		"headers policy":  {edgeHeaders, "unknown"},
		"web ACL":         {edgeWebACL, "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			c := edgeScan(t, kind, "us-east-1", func(*http.Request) (*http.Response, error) {
				return discoveryXML(200, edgeList(kind, "", edgeDistribution("E1", replace...)))
			})
			if c.Status != inventory.Incomplete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
		})
	}
}

// AWS WAF Classic reports only a generated ID, which differs in every account.
func TestInventoryDistributionClassicWebACL(t *testing.T) {
	const kind = "aws_cloudfront_distribution"
	c := edgeScan(t, kind, "us-east-1", func(*http.Request) (*http.Response, error) {
		return discoveryXML(200, edgeList(kind, "", edgeDistribution("E1", edgeWebACL, identityKeyID)))
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 {
		t.Fatal(c)
	}
	checkOptional(t, c.Resources[0], map[string]string{"web_acl_name": ""})
}

func TestInventoryOriginAccessControls(t *testing.T) {
	const kind = "aws_cloudfront_origin_access_control"
	c := edgeScan(t, kind, "us-east-1", func(*http.Request) (*http.Response, error) {
		return discoveryXML(200, edgeList(kind, "", `<Id>E327GJI25M56DG</Id><Name>assets</Name><Description>not-for-output</Description><SigningProtocol>sigv4</SigningProtocol><SigningBehavior>always</SigningBehavior><OriginAccessControlOriginType>s3</OriginAccessControlOriginType>`))
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Name != "assets" || c.Resources[0].Ownership != "unknown" {
		t.Fatal(c)
	}
	checkOptional(t, c.Resources[0], map[string]string{"origin_access_control_origin_type": "s3", "signing_behavior": "always", "signing_protocol": "sigv4"})
}

func TestInventoryCachePolicies(t *testing.T) {
	const kind = "aws_cloudfront_cache_policy"
	policy := func(id, typ, ttl string) string {
		return `<Type>` + typ + `</Type><CachePolicy><Id>` + id + `</Id><CachePolicyConfig><Name>assets</Name><Comment>not-for-output</Comment>` + ttl + `
			<ParametersInCacheKeyAndForwardedToOrigin><EnableAcceptEncodingGzip>true</EnableAcceptEncodingGzip>
			<HeadersConfig><HeaderBehavior>whitelist</HeaderBehavior><Headers><Quantity>1</Quantity><Items><Name>not-for-output</Name></Items></Headers></HeadersConfig>
			<CookiesConfig><CookieBehavior>none</CookieBehavior></CookiesConfig>
			<QueryStringsConfig><QueryStringBehavior>allExcept</QueryStringBehavior><QueryStrings><Quantity>1</Quantity><Items><Name>not-for-output</Name></Items></QueryStrings></QueryStringsConfig>
			</ParametersInCacheKeyAndForwardedToOrigin></CachePolicyConfig></CachePolicy>`
	}
	c := edgeScan(t, kind, "us-east-1", func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("Marker") == "" {
			return discoveryXML(200, edgeList(kind, "next", policy(edgeManaged, "managed", "")))
		}
		return discoveryXML(200, edgeList(kind, "", policy(edgePolicy, "custom", `<MinTTL>0</MinTTL><MaxTTL>31536000</MaxTTL>`)))
	})
	if c.Status != inventory.Complete || len(c.Resources) != 2 {
		t.Fatal(c)
	}
	if r := c.Resources[0]; r.ID != edgeManaged || r.Ownership != "external" || !slices.Equal(r.Evidence, []string{"provider-managed"}) {
		t.Error(r)
	}
	if r := c.Resources[1]; r.ID != edgePolicy || r.Ownership != "account" {
		t.Error(r)
	}
	checkOptional(t, c.Resources[1], map[string]string{"min_ttl": "0", "default_ttl": "", "max_ttl": "31536000",
		"enable_accept_encoding_gzip": "true", "enable_accept_encoding_brotli": "",
		"cookie_behavior": "none", "header_behavior": "whitelist", "query_string_behavior": "allExcept"})
}

func TestInventoryRequestAndHeadersPolicies(t *testing.T) {
	const none = inventory.NotSet
	type fields = map[string]string
	request := func(id, typ, body string) string {
		return `<Type>` + typ + `</Type><OriginRequestPolicy><Id>` + id + `</Id><OriginRequestPolicyConfig><Name>assets</Name><Comment>not-for-output</Comment>` + body + `</OriginRequestPolicyConfig></OriginRequestPolicy>`
	}
	headers := func(id, typ, body string) string {
		return `<Type>` + typ + `</Type><ResponseHeadersPolicy><Id>` + id + `</Id><ResponseHeadersPolicyConfig><Name>assets</Name><Comment>not-for-output</Comment>` + body + `</ResponseHeadersPolicyConfig></ResponseHeadersPolicy>`
	}
	for _, tc := range []struct {
		kind   string
		policy func(id, typ, body string) string
		rows   []fieldRow
	}{
		{"aws_cloudfront_origin_request_policy", request, []fieldRow{
			{`<CookiesConfig><CookieBehavior>whitelist</CookieBehavior><Cookies><Quantity>1</Quantity><Items><Name>not-for-output</Name></Items></Cookies></CookiesConfig><HeadersConfig><HeaderBehavior>allViewer</HeaderBehavior></HeadersConfig><QueryStringsConfig><QueryStringBehavior>all</QueryStringBehavior></QueryStringsConfig>`,
				fields{"cookie_behavior": "whitelist", "header_behavior": "allViewer", "query_string_behavior": "all"}},
			{`<CookiesConfig><CookieBehavior>none</CookieBehavior></CookiesConfig><HeadersConfig><HeaderBehavior>none</HeaderBehavior></HeadersConfig><QueryStringsConfig><QueryStringBehavior>none</QueryStringBehavior></QueryStringsConfig>`,
				fields{"cookie_behavior": "none", "header_behavior": "none", "query_string_behavior": "none"}},
			{"", fields{"cookie_behavior": "", "header_behavior": "", "query_string_behavior": ""}},
		}},
		{"aws_cloudfront_response_headers_policy", headers, []fieldRow{
			{`<CorsConfig><AccessControlAllowOrigins><Quantity>1</Quantity><Items><Origin>not-for-output</Origin></Items></AccessControlAllowOrigins><AccessControlAllowCredentials>true</AccessControlAllowCredentials><AccessControlMaxAgeSec>600</AccessControlMaxAgeSec></CorsConfig>
				<SecurityHeadersConfig><XSSProtection><Protection>true</Protection><ReportUri>not-for-output</ReportUri></XSSProtection><FrameOptions><FrameOption>DENY</FrameOption></FrameOptions><StrictTransportSecurity><AccessControlMaxAgeSec>31536000</AccessControlMaxAgeSec></StrictTransportSecurity></SecurityHeadersConfig>
				<ServerTimingHeadersConfig><Enabled>true</Enabled></ServerTimingHeadersConfig>
				<CustomHeadersConfig><Quantity>1</Quantity><Items><ResponseHeadersPolicyCustomHeader><Header>not-for-output</Header><Value>not-for-output</Value></ResponseHeadersPolicyCustomHeader></Items></CustomHeadersConfig>
				<RemoveHeadersConfig><Quantity>1</Quantity><Items><ResponseHeadersPolicyRemoveHeader><Header>not-for-output</Header></ResponseHeadersPolicyRemoveHeader></Items></RemoveHeadersConfig>`,
				fields{"cors_configured": "true", "cors_allow_credentials": "true", "cors_max_age_seconds": "600", "security_headers": "frame-options,strict-transport-security,xss-protection",
					"frame_option": "DENY", "hsts_max_age_seconds": "31536000", "server_timing_enabled": "true", "custom_header_count": "1", "removed_header_count": "1"}},
			{"", fields{"cors_configured": "false", "cors_allow_credentials": none, "cors_max_age_seconds": none, "security_headers": none,
				"frame_option": none, "hsts_max_age_seconds": none, "server_timing_enabled": "false", "custom_header_count": "0", "removed_header_count": "0"}},
			{`<CorsConfig/><SecurityHeadersConfig><FrameOptions/><StrictTransportSecurity/></SecurityHeadersConfig>`, fields{"cors_allow_credentials": "", "cors_max_age_seconds": none, "frame_option": "", "hsts_max_age_seconds": ""}},
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			scan := func(items ...string) inventory.Collection {
				return edgeScan(t, tc.kind, "us-east-1", func(*http.Request) (*http.Response, error) { return discoveryXML(200, edgeList(tc.kind, "", items...)) })
			}
			checkFieldRows(t, tc.kind, tc.rows, func(body string) inventory.Collection { return scan(tc.policy(edgePolicy, "custom", body)) })
			c := scan(tc.policy(edgeManaged, "managed", ""), tc.policy(edgePolicy, "custom", ""))
			if c.Status != inventory.Complete || len(c.Resources) != 2 || c.Resources[0].ID != edgeManaged || c.Resources[0].Ownership != "external" || c.Resources[1].Ownership != "account" || c.Resources[1].Name != "assets" {
				t.Error(c)
			}
			c = scan(tc.policy(edgePolicy, "custom", ""), tc.policy(edgePolicy, "custom", ""), tc.policy("other", "custom", ""), tc.policy(edgeManaged, "future", ""))
			if c.Status != inventory.Incomplete || len(c.Resources) != 1 {
				t.Error(c)
			}
		})
	}
	// A short nested list would record too low a count.
	c := edgeScan(t, "aws_cloudfront_response_headers_policy", "us-east-1", func(*http.Request) (*http.Response, error) {
		return discoveryXML(200, edgeList("aws_cloudfront_response_headers_policy", "", headers(edgePolicy, "custom", `<CustomHeadersConfig><Quantity>2</Quantity></CustomHeadersConfig>`)))
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].Config["custom_header_count"] != "" {
		t.Error(c)
	}
}

func TestInventoryCloudFrontCoverage(t *testing.T) {
	denied := `<ErrorResponse><Error><Code>AccessDenied</Code><Message>not-for-output</Message></Error></ErrorResponse>`
	for kind, permission := range map[string]string{
		"aws_cloudfront_distribution":            "cloudfront:ListDistributions",
		"aws_cloudfront_origin_access_control":   "cloudfront:ListOriginAccessControls",
		"aws_cloudfront_cache_policy":            "cloudfront:ListCachePolicies",
		"aws_cloudfront_origin_request_policy":   "cloudfront:ListOriginRequestPolicies",
		"aws_cloudfront_response_headers_policy": "cloudfront:ListResponseHeadersPolicies",
	} {
		empty := edgeList(kind, "")
		for _, tc := range []struct {
			name, status string
			pages        []string
		}{
			{"empty", inventory.Complete, []string{empty}},
			{"denied", inventory.Denied, []string{denied}},
			{"late denial", inventory.Incomplete, []string{edgeList(kind, "next"), denied}},
			{"repeated marker", inventory.Incomplete, []string{edgeList(kind, "next"), edgeList(kind, "next")}},
			{"no list", inventory.Incomplete, []string{`<Unknown/>`}},
			{"missing items", inventory.Incomplete, []string{strings.Replace(empty, "<Quantity>0<", "<Quantity>1<", 1)}},
			{"unknown count", inventory.Incomplete, []string{strings.Replace(empty, "<Quantity>0</Quantity>", "", 1)}},
			{"missing marker", inventory.Incomplete, []string{strings.Replace(empty, ">false<", ">true<", 1)}},
		} {
			if tc.name == "missing marker" && strings.HasSuffix(kind, "_policy") {
				continue // This list has no truncation flag.
			}
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				calls := 0
				c := edgeScan(t, kind, "us-east-1", func(*http.Request) (*http.Response, error) {
					if calls == len(tc.pages) {
						t.Fatal("unexpected page")
					}
					body := tc.pages[calls]
					calls++
					if body == denied {
						return discoveryXML(403, body)
					}
					return discoveryXML(200, body)
				})
				if c.Status != tc.status || calls != len(tc.pages) || len(c.Resources) != 0 || (c.Permission == permission) != (tc.status == inventory.Denied) {
					t.Fatal(c)
				}
			})
		}
	}
}

// CloudFront counts the returned items of these lists. A short page would let
// the missing object look absent.
func TestInventoryCloudFrontShortPages(t *testing.T) {
	for kind, item := range map[string]string{
		"aws_cloudfront_origin_access_control":   `<Id>E327GJI25M56DG</Id>`,
		"aws_cloudfront_cache_policy":            `<Type>custom</Type><CachePolicy><Id>` + edgePolicy + `</Id><CachePolicyConfig/></CachePolicy>`,
		"aws_cloudfront_origin_request_policy":   `<Type>custom</Type><OriginRequestPolicy><Id>` + edgeRequest + `</Id><OriginRequestPolicyConfig/></OriginRequestPolicy>`,
		"aws_cloudfront_response_headers_policy": `<Type>custom</Type><ResponseHeadersPolicy><Id>` + edgeHeaders + `</Id><ResponseHeadersPolicyConfig/></ResponseHeadersPolicy>`,
	} {
		t.Run(kind, func(t *testing.T) {
			c := edgeScan(t, kind, "us-east-1", func(*http.Request) (*http.Response, error) {
				return discoveryXML(200, strings.Replace(edgeList(kind, "", item), "<Quantity>1<", "<Quantity>2<", 1))
			})
			if c.Status != inventory.Incomplete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
		})
	}
}
