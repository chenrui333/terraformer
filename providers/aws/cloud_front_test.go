// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestCloudFrontResourceName(t *testing.T) {
	if got, want := cloudFrontResourceName("resource-id", "friendly-name"), "friendly-name"; got != want {
		t.Fatalf("cloudFrontResourceName() = %q, want %q", got, want)
	}
	if got, want := cloudFrontResourceName("resource-id", ""), "resource-id"; got != want {
		t.Fatalf("cloudFrontResourceName() = %q, want %q", got, want)
	}
}

func cloudFrontTestReader(t *testing.T, handler http.HandlerFunc) *cloudfrontSDKReader {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return (*cloudfrontSDKReader)(cloudfront.NewFromConfig(aws.Config{
		Region: "us-east-1", Credentials: aws.AnonymousCredentials{}, BaseEndpoint: &server.URL,
	}))
}

func TestCloudFrontExactIDsAvoidUnrelatedLists(t *testing.T) {
	svc := cloudFrontTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		switch r.URL.Path {
		case "/2020-05-31/anycast-ip-list/IP1":
			fmt.Fprint(w, `<AnycastIpList><Id>IP1</Id><Name>ips</Name><IpCount>21</IpCount><Status>Deployed</Status></AnycastIpList>`)
		case "/2020-05-31/connection-group/CG1":
			fmt.Fprint(w, `<ConnectionGroup><Id>CG1</Id><Name>site</Name><Status>Deployed</Status><IsDefault>false</IsDefault></ConnectionGroup>`)
		case "/2020-05-31/distributions/D1/monitoring-subscription":
			fmt.Fprint(w, `<MonitoringSubscription><RealtimeMetricsSubscriptionConfig><RealtimeMetricsSubscriptionStatus>Enabled</RealtimeMetricsSubscriptionStatus></RealtimeMetricsSubscriptionConfig></MonitoringSubscription>`)
		default:
			t.Errorf("unexpected CloudFront request: %s", r.URL)
			w.WriteHeader(http.StatusForbidden)
		}
	})
	g := &CloudFrontGenerator{}
	if err := g.ParseFilters([]string{
		"Type=cloudfront_monitoring_subscription;Name=id;Value=D1",
		"Type=aws_cloudfront_connection_group;Name=id;Value=CG1",
		"Type=cloudfront_anycast_ip_list;Name=id;Value=IP1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := g.loadResources(svc); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	want := map[string]string{
		"aws_cloudfront_monitoring_subscription": "D1",
		"aws_cloudfront_anycast_ip_list":         "IP1",
		"aws_cloudfront_connection_group":        "CG1",
	}
	for _, resource := range g.Resources {
		kind := resource.InstanceInfo.Type
		if id, ok := want[kind]; !ok || resource.InstanceState.ID != id {
			t.Fatalf("unexpected %s %s", kind, resource.InstanceState.ID)
		}
		if kind == "aws_cloudfront_monitoring_subscription" && resource.InstanceState.Attributes["distribution_id"] != "D1" {
			t.Error("subscription missing parent ID")
		}
		delete(want, kind)
	}
	if len(want) != 0 {
		t.Fatalf("missing resources: %v", want)
	}
}

func TestCloudFrontSubscriptionDiscovery(t *testing.T) {
	for _, code := range []string{"NoSuchMonitoringSubscription", "NoSuchDistribution", "AccessDenied"} {
		t.Run(code, func(t *testing.T) {
			svc := cloudFrontTestReader(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				switch r.URL.Path {
				case "/2020-05-31/distribution":
					fmt.Fprint(w, `<DistributionList><Items>
						<DistributionSummary><Id>tenant</Id><ConnectionMode>tenant-only</ConnectionMode></DistributionSummary>
						<DistributionSummary><Id>D1</Id></DistributionSummary>
						<DistributionSummary><Id>D2</Id></DistributionSummary>
						</Items><IsTruncated>false</IsTruncated></DistributionList>`)
				case "/2020-05-31/distributions/D1/monitoring-subscription":
					status := http.StatusNotFound
					if code == "AccessDenied" {
						status = http.StatusForbidden
					}
					w.WriteHeader(status)
					fmt.Fprintf(w, `<ErrorResponse><Error><Code>%s</Code><Message>fixture</Message></Error></ErrorResponse>`, code)
				case "/2020-05-31/distributions/D2/monitoring-subscription":
					fmt.Fprint(w, `<MonitoringSubscription><RealtimeMetricsSubscriptionConfig><RealtimeMetricsSubscriptionStatus>Enabled</RealtimeMetricsSubscriptionStatus></RealtimeMetricsSubscriptionConfig></MonitoringSubscription>`)
				default:
					t.Errorf("unexpected request: %s", r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			g := &CloudFrontGenerator{}
			if err := g.ParseFilters([]string{"Type=cloudfront_monitoring_subscription;Name=distribution_id;Value=D2"}); err != nil {
				t.Fatal(err)
			}
			err := g.loadResources(svc)
			if code == "AccessDenied" {
				var denied *types.AccessDenied
				if !errors.As(err, &denied) {
					t.Fatalf("expected AccessDenied, got %v", err)
				}
				return
			}
			if err != nil || len(g.Resources) != 1 || g.Resources[0].InstanceInfo.Type != "aws_cloudfront_monitoring_subscription" ||
				g.Resources[0].InstanceState.ID != "D2" {
				t.Fatalf("expected only the surviving subscription: %#v, %v", g.Resources, err)
			}
		})
	}
}

func TestCloudFrontCustomPolicyPagination(t *testing.T) {
	svc := cloudFrontTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2020-05-31/cache-policy" || r.URL.Query().Get("Type") != "custom" {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/xml")
		switch r.URL.Query().Get("Marker") {
		case "":
			if r.URL.Query().Has("Marker") {
				t.Error("empty marker restarted pagination")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `<CachePolicyList><Items><CachePolicySummary><Type>managed</Type><CachePolicy><Id>builtin</Id></CachePolicy></CachePolicySummary></Items><NextMarker>second</NextMarker></CachePolicyList>`)
		case "second":
			fmt.Fprint(w, `<CachePolicyList><Items><CachePolicySummary><Type>custom</Type><CachePolicy><Id>custom-id</Id></CachePolicy></CachePolicySummary></Items><NextMarker/></CachePolicyList>`)
		default:
			t.Errorf("unexpected marker %s", r.URL)
		}
	})
	g := &CloudFrontGenerator{}
	if err := g.ParseFilters([]string{"Type=cloudfront_cache_policy;Name=id;Value=custom-id"}); err != nil {
		t.Fatal(err)
	}
	if err := g.loadResources(svc); err != nil || len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "custom-id" {
		t.Fatalf("expected second-page custom policy, got %#v, %v", g.Resources, err)
	}
}

func TestCloudFrontSkipUnmanageableAllocationsAndGroups(t *testing.T) {
	g := &CloudFrontGenerator{}
	for _, list := range []types.AnycastIpListSummary{
		{Status: aws.String("Deploying"), IpCount: aws.Int32(3)},
		{Status: aws.String("Failed"), IpCount: aws.Int32(3)},
		{Status: aws.String("Deployed"), IpCount: aws.Int32(5)},
		{Status: aws.String("Deployed"), IpCount: aws.Int32(3), IpamConfig: &types.IpamConfig{}},
		{Status: aws.String("Deployed"), IpCount: aws.Int32(3), IpAddressType: types.IpAddressTypeDualStack},
	} {
		list.Id, list.Name = aws.String("IP"), aws.String("my-ips")
		g.addAnycastIPList(list)
	}
	for _, group := range []types.ConnectionGroupSummary{
		{Status: aws.String("Deployed"), IsDefault: aws.Bool(true)},
		{Status: aws.String("Deployed")},
		{Status: aws.String("InProgress"), IsDefault: aws.Bool(false)},
		{Status: aws.String("Deployed"), IsDefault: aws.Bool(false), ViewerFallback: &types.ViewerFallback{}},
	} {
		group.Id, group.Name = aws.String("CG"), aws.String("my-group")
		g.addConnectionGroup(group)
	}
	if len(g.Resources) != 0 {
		t.Fatalf("unexpected resources: %#v", g.Resources)
	}
}

func TestCloudFrontPostConvertHookLinksDistributionReferences(t *testing.T) {
	distribution := terraformutils.NewSimpleResource("distribution-1", "distribution-1", "aws_cloudfront_distribution", "aws", cloudFrontAllowEmptyValues)
	distribution.Item = map[string]interface{}{
		"default_cache_behavior": []interface{}{
			map[string]interface{}{
				"cache_policy_id":            "cache-1",
				"origin_request_policy_id":   "origin-request-1",
				"response_headers_policy_id": "response-headers-1",
			},
		},
		"ordered_cache_behavior": []interface{}{
			map[string]interface{}{
				"cache_policy_id":            "cache-1",
				"origin_request_policy_id":   "origin-request-1",
				"response_headers_policy_id": "response-headers-1",
			},
		},
		"origin": []interface{}{
			map[string]interface{}{
				"origin_access_control_id": "origin-access-control-1",
			},
		},
	}

	cachePolicy := terraformutils.NewSimpleResource("cache-1", "cache-1", "aws_cloudfront_cache_policy", "aws", cloudFrontAllowEmptyValues)
	originRequestPolicy := terraformutils.NewSimpleResource("origin-request-1", "origin-request-1", "aws_cloudfront_origin_request_policy", "aws", cloudFrontAllowEmptyValues)
	responseHeadersPolicy := terraformutils.NewSimpleResource("response-headers-1", "response-headers-1", "aws_cloudfront_response_headers_policy", "aws", cloudFrontAllowEmptyValues)
	originAccessControl := terraformutils.NewSimpleResource("origin-access-control-1", "origin-access-control-1", "aws_cloudfront_origin_access_control", "aws", cloudFrontAllowEmptyValues)

	g := &CloudFrontGenerator{}
	g.Resources = []terraformutils.Resource{
		distribution,
		cachePolicy,
		originRequestPolicy,
		responseHeadersPolicy,
		originAccessControl,
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatalf("PostConvertHook() error = %v", err)
	}

	defaultBehavior := g.Resources[0].Item["default_cache_behavior"].([]interface{})[0].(map[string]interface{})
	orderedBehavior := g.Resources[0].Item["ordered_cache_behavior"].([]interface{})[0].(map[string]interface{})
	origin := g.Resources[0].Item["origin"].([]interface{})[0].(map[string]interface{})

	wantCacheRef := "$" + "{aws_cloudfront_cache_policy." + cachePolicy.ResourceName + ".id}"
	wantOriginRequestRef := "$" + "{aws_cloudfront_origin_request_policy." + originRequestPolicy.ResourceName + ".id}"
	wantResponseHeadersRef := "$" + "{aws_cloudfront_response_headers_policy." + responseHeadersPolicy.ResourceName + ".id}"
	wantOriginAccessControlRef := "$" + "{aws_cloudfront_origin_access_control." + originAccessControl.ResourceName + ".id}"

	if got := defaultBehavior["cache_policy_id"]; got != wantCacheRef {
		t.Fatalf("default cache_policy_id = %q, want %q", got, wantCacheRef)
	}
	if got := defaultBehavior["origin_request_policy_id"]; got != wantOriginRequestRef {
		t.Fatalf("default origin_request_policy_id = %q, want %q", got, wantOriginRequestRef)
	}
	if got := defaultBehavior["response_headers_policy_id"]; got != wantResponseHeadersRef {
		t.Fatalf("default response_headers_policy_id = %q, want %q", got, wantResponseHeadersRef)
	}
	if got := orderedBehavior["cache_policy_id"]; got != wantCacheRef {
		t.Fatalf("ordered cache_policy_id = %q, want %q", got, wantCacheRef)
	}
	if got := origin["origin_access_control_id"]; got != wantOriginAccessControlRef {
		t.Fatalf("origin_access_control_id = %q, want %q", got, wantOriginAccessControlRef)
	}
}
