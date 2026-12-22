// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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
		case "/2020-05-31/key-value-store/my-store":
			fmt.Fprint(w, `<KeyValueStore><Name>my-store</Name><Id>different-uuid</Id><Status>READY</Status></KeyValueStore>`)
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
		"Type=cloudfront_key_value_store;Name=id;Value=my-store",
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
		"aws_cloudfront_key_value_store":         "my-store",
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

func TestCloudFrontKeyValueStoreNameAvoidsAccountList(t *testing.T) {
	svc := cloudFrontTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Path != "/2020-05-31/key-value-store/my-store" {
			t.Errorf("unexpected account or sibling read: %s", r.URL)
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `<ErrorResponse><Error><Code>AccessDenied</Code></Error></ErrorResponse>`)
			return
		}
		fmt.Fprint(w, `<KeyValueStore><Name>my-store</Name><Id>store-uuid</Id><Status>READY</Status></KeyValueStore>`)
	})
	for _, filters := range [][]string{
		{"Type=aws_cloudfront_key_value_store;Name=name;Value=my-store"},
		{"cloudfront_key_value_store=other:my-store", "Type=cloudfront_key_value_store;Name=name;Value=my-store"},
		{"cloudfront_key_value_store=my-store:blocked", "cloudfront_key_value_store=my-store"},
	} {
		g := &CloudFrontGenerator{}
		if err := g.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		if err := g.loadResources(svc); err != nil {
			t.Fatal(err)
		}
		g.InitialCleanup()
		if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "my-store" {
			t.Fatalf("wrong key value store inventory: %+v", g.Resources)
		}
	}
}

func TestCloudFrontGlobalFilterNarrowsTypedLookup(t *testing.T) {
	svc := cloudFrontTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2020-05-31/key-value-store/allowed" {
			t.Errorf("excluded store read: %s", r.URL)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `<KeyValueStore><Name>allowed</Name><Id>uuid</Id><Status>READY</Status></KeyValueStore>`)
	})
	g := &CloudFrontGenerator{}
	if err := g.ParseFilters([]string{"Name=id;Value=allowed", "Type=cloudfront_key_value_store;Name=name;Value=blocked:allowed"}); err != nil {
		t.Fatal(err)
	}
	if err := g.loadKeyValueStores(svc); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "allowed" {
		t.Fatalf("wrong store inventory: %+v", g.Resources)
	}
}

func TestCloudFrontFilteredSubscriptionSkipsUnrelatedDistributions(t *testing.T) {
	svc := cloudFrontTestReader(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2020-05-31/distributions/D2/monitoring-subscription" {
			t.Errorf("unrelated request: %s", r.URL)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<MonitoringSubscription><RealtimeMetricsSubscriptionConfig><RealtimeMetricsSubscriptionStatus>Enabled</RealtimeMetricsSubscriptionStatus></RealtimeMetricsSubscriptionConfig></MonitoringSubscription>`)
	})
	for _, tc := range []struct {
		filters []string
		want    int
	}{
		{[]string{"Type=cloudfront_monitoring_subscription;Name=distribution_id;Value=D2"}, 1},
		{[]string{"cloudfront_monitoring_subscription=D1:D2", "Type=cloudfront_monitoring_subscription;Name=distribution_id;Value=D2"}, 1},
		{[]string{"cloudfront_monitoring_subscription=D1", "Type=cloudfront_monitoring_subscription;Name=distribution_id;Value=D2"}, 0},
	} {
		g := &CloudFrontGenerator{}
		if err := g.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		if err := g.loadResources(svc); err != nil {
			t.Fatal(err)
		}
		if len(g.Resources) != tc.want || (tc.want != 0 && g.Resources[0].InstanceState.ID != "D2") {
			t.Fatalf("wrong subscriptions for %v: %#v", tc.filters, g.Resources)
		}
	}
}

func TestCloudFrontOptionalUnavailable(t *testing.T) {
	g := &CloudFrontGenerator{}
	for _, err := range []error{&types.AccessDenied{}, &types.UnsupportedOperation{}, &types.EntityNotFound{}} {
		if !g.optionalUnavailable("cloudfront_function", fmt.Errorf("list: %w", err)) {
			t.Errorf("expected unavailable optional family: %v", err)
		}
	}
	message := "User: arn:aws:iam::123456789012:user/fixture is not authorized to perform: cloudfront:ListFunctions"
	if g.optionalUnavailable("cloudfront_function", &types.AccessDenied{Message: &message}) {
		t.Error("suppressed a missing IAM permission")
	}
	if g.optionalUnavailable("cloudfront_function", errors.New("malformed XML")) {
		t.Error("suppressed an unexpected response error")
	}
	if err := g.ParseFilters([]string{"Type=cloudfront_function;Name=id;Value=my-function"}); err != nil {
		t.Fatal(err)
	}
	if g.optionalUnavailable("cloudfront_function", &types.AccessDenied{}) {
		t.Error("suppressed denial of an explicitly selected family")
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
						<DistributionSummary><Id>tenant</Id><Status>Deployed</Status><ConnectionMode>tenant-only</ConnectionMode></DistributionSummary>
						<DistributionSummary><Id>pending</Id><Status>InProgress</Status></DistributionSummary>
						<DistributionSummary><Id>D1</Id><Status>Deployed</Status></DistributionSummary>
						<DistributionSummary><Id>D2</Id><Status>Deployed</Status></DistributionSummary>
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
			if err := g.ParseFilters([]string{"Type=cloudfront_monitoring_subscription;Name=monitoring_subscription.0.realtime_metrics_subscription_config.0.realtime_metrics_subscription_status;Value=Enabled"}); err != nil {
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

func TestCloudFrontReportsUndeployedDistributions(t *testing.T) {
	svc := cloudFrontTestReader(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<DistributionList><Items>
			<DistributionSummary><Id>D1</Id><Status>InProgress</Status></DistributionSummary>
			<DistributionSummary><Id>D2</Id><Status>InProgress</Status></DistributionSummary>
			</Items><IsTruncated>false</IsTruncated></DistributionList>`)
	})
	output := captureDiscoveryLog(t)
	g := &CloudFrontGenerator{}
	if err := g.ParseFilters([]string{"cloudfront_distribution=D1"}); err != nil {
		t.Fatal(err)
	}
	if err := g.loadResources(svc); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 0 || !strings.Contains(output.String(), "Skipping CloudFront distribution D1") ||
		strings.Contains(output.String(), "D2") {
		t.Fatalf("expected a diagnostic for the selected distribution only: %v, %s", g.Resources, output)
	}
}

func TestCloudFrontRejectsIncompleteInventory(t *testing.T) {
	for _, tc := range []struct{ filter, body string }{
		{"cloudfront_distribution=D1", `<DistributionList><IsTruncated>true</IsTruncated></DistributionList>`},
		{"cloudfront_cache_policy=C1", `<CachePolicyList><NextMarker>cycle</NextMarker></CachePolicyList>`},
		{"cloudfront_origin_request_policy=O1", `<OriginRequestPolicyList><NextMarker>cycle</NextMarker></OriginRequestPolicyList>`},
		{"cloudfront_response_headers_policy=R1", `<ResponseHeadersPolicyList><NextMarker>cycle</NextMarker></ResponseHeadersPolicyList>`},
		{"cloudfront_origin_access_control=A1", `<OriginAccessControlList><IsTruncated>true</IsTruncated></OriginAccessControlList>`},
		{"cloudfront_origin_access_identity=I1", `<CloudFrontOriginAccessIdentityList><IsTruncated>true</IsTruncated><NextMarker>cycle</NextMarker></CloudFrontOriginAccessIdentityList>`},
		{"cloudfront_realtime_log_config=L1", `<RealtimeLogConfigs><NextMarker>cycle</NextMarker></RealtimeLogConfigs>`},
		{"cloudfront_function=F1", `<FunctionList><NextMarker>cycle</NextMarker></FunctionList>`},
		{"cloudfront_public_key=K1", `<PublicKeyList><NextMarker>cycle</NextMarker></PublicKeyList>`},
		{"cloudfront_key_group=G1", `<KeyGroupList><NextMarker>cycle</NextMarker></KeyGroupList>`},
		{"cloudfront_field_level_encryption_config=E1", `<FieldLevelEncryptionList><NextMarker>cycle</NextMarker></FieldLevelEncryptionList>`},
		{"cloudfront_field_level_encryption_profile=P1", `<FieldLevelEncryptionProfileList><NextMarker>cycle</NextMarker></FieldLevelEncryptionProfileList>`},
		{"cloudfront_continuous_deployment_policy=C1", `<ContinuousDeploymentPolicyList><NextMarker>cycle</NextMarker></ContinuousDeploymentPolicyList>`},
		{"cloudfront_vpc_origin=V1", `<VpcOriginList><NextMarker>cycle</NextMarker></VpcOriginList>`},
		{"Type=cloudfront_key_value_store;Name=status;Value=READY", `<KeyValueStoreList><NextMarker>cycle</NextMarker></KeyValueStoreList>`},
		{"Type=cloudfront_anycast_ip_list;Name=name;Value=ips", `<AnycastIpListCollection><NextMarker>cycle</NextMarker></AnycastIpListCollection>`},
		{"Type=cloudfront_connection_group;Name=name;Value=site", `<ListConnectionGroupsResult><NextMarker>cycle</NextMarker></ListConnectionGroupsResult>`},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			calls := 0
			g := &CloudFrontGenerator{AWSService: discoveryService(func(*http.Request) (*http.Response, error) {
				calls++
				if calls > 2 {
					t.Fatal("repeated a cursor")
				}
				return discoveryXML(200, tc.body)
			})}
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err == nil {
				t.Fatal("accepted partial CloudFront inventory")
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

func TestCloudFrontConnectionGroupWaitDefault(t *testing.T) {
	for _, tc := range []struct {
		seed string
		want bool
	}{
		{"null", true},
		{"false", false},
	} {
		t.Run(tc.seed, func(t *testing.T) {
			const wait = "wait_for_deployment"
			r := terraformutils.NewSimpleResource("CG", "CG", "aws_cloudfront_connection_group", "aws", nil)
			r.Item = map[string]any{}
			if tc.seed == "false" {
				r.InstanceState.Attributes[wait] = "false"
				r.Item[wait] = false
			}
			r.InstanceState.SetTypedAttributes([]byte(`{"id":"CG","timeouts":null,"wait_for_deployment":` + tc.seed + `}`))
			g := &CloudFrontGenerator{}
			g.Resources = []terraformutils.Resource{r}
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			var attrs map[string]any
			if err := json.Unmarshal(r.InstanceState.TypedAttributes, &attrs); err != nil {
				t.Fatal(err)
			}
			if !r.InstanceState.HasCurrentTypedAttributes() || attrs[wait] != tc.want ||
				r.InstanceState.Attributes[wait] != fmt.Sprint(tc.want) || r.Item[wait] != tc.want ||
				attrs["id"] != "CG" || attrs["timeouts"] != nil {
				t.Fatalf("inconsistent group: state=%v, attributes=%v, HCL=%v", attrs, r.InstanceState.Attributes, r.Item)
			}
		})
	}
}

func TestCloudFrontAnycastReferences(t *testing.T) {
	list := terraformutils.NewSimpleResource("IP1", "friendly-name", "aws_cloudfront_anycast_ip_list", "aws", nil)
	g := &CloudFrontGenerator{}
	for _, kind := range []string{"aws_cloudfront_distribution", "aws_cloudfront_connection_group"} {
		r := terraformutils.NewSimpleResource("D1", "D1", kind, "aws", nil)
		r.Item = map[string]interface{}{"anycast_ip_list_id": "IP1"}
		g.Resources = append(g.Resources, r)
	}
	external := terraformutils.NewSimpleResource("D2", "D2", "aws_cloudfront_distribution", "aws", nil)
	external.Item = map[string]interface{}{"anycast_ip_list_id": "external"}
	g.Resources = append(g.Resources, external, list)
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	for _, r := range g.Resources[:2] {
		if got := r.Item["anycast_ip_list_id"]; got != "${aws_cloudfront_anycast_ip_list."+list.ResourceName+".id}" {
			t.Errorf("%s has incorrect reference %v", r.InstanceInfo.Type, got)
		}
	}
	if external.Item["anycast_ip_list_id"] != "external" {
		t.Error("rewrote an Anycast list outside the selected inventory")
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
