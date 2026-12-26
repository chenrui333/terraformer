// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	route53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
)

const (
	testRoute53ZoneID      = "Z1234567890"
	testRoute53QueryLogID  = "qlc-1234567890"
	testRoute53KMSKeyARN   = "arn:aws:kms:us-east-1:123456789012:key/12345678-1234-1234-1234-123456789012"
	testRoute53LogGroupARN = "arn:aws:logs:us-east-1:123456789012:log-group:/aws/route53/example"
)

func TestWildcardUnescape(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"escaped wildcard", "\\052.example.com", "*.example.com"},
		{"no wildcard", "www.example.com", "www.example.com"},
		{"empty string", "", ""},
		{"only wildcard", "\\052", "*"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := wildcardUnescape(tc.input); got != tc.want {
				t.Errorf("wildcardUnescape(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestCleanZoneID(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"with prefix", "/hostedzone/Z1234ABC", "Z1234ABC"},
		{"without prefix", "Z1234ABC", "Z1234ABC"},
		{"empty string", "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanZoneID(tc.input); got != tc.want {
				t.Errorf("cleanZoneID(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestCleanPrefix(t *testing.T) {
	tests := []struct {
		name   string
		id     string
		prefix string
		want   string
	}{
		{"matching prefix", "/hostedzone/Z123", "/hostedzone/", "Z123"},
		{"no match", "Z123", "/hostedzone/", "Z123"},
		{"empty id", "", "/hostedzone/", ""},
		{"empty prefix", "/hostedzone/Z123", "", "/hostedzone/Z123"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanPrefix(tc.id, tc.prefix); got != tc.want {
				t.Errorf("cleanPrefix(%q, %q) = %q, want %q", tc.id, tc.prefix, got, tc.want)
			}
		})
	}
}

func TestRoute53RejectsIncompleteRecordPagination(t *testing.T) {
	for _, cursor := range []string{"", "<NextRecordName>api.example.</NextRecordName><NextRecordType>A</NextRecordType><NextRecordIdentifier>blue</NextRecordIdentifier>"} {
		calls := 0
		service := discoveryService(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls > 2 {
				t.Fatal("repeated a cursor")
			}
			if calls == 2 && r.URL.Query().Get("identifier") != "blue" {
				t.Fatal("did not continue at the next routing identifier")
			}
			return discoveryXML(200, `<ListResourceRecordSetsResponse><IsTruncated>true</IsTruncated>`+cursor+`</ListResourceRecordSetsResponse>`)
		})
		cfg, err := service.generateConfig()
		if err != nil {
			t.Fatal(err)
		}
		svc := (*route53SDKReader)(route53.NewFromConfig(cfg))
		if _, err := (Route53Generator{}).createRecordsResources(svc, testRoute53ZoneID); err == nil {
			t.Fatal("accepted partial Route 53 inventory")
		}
	}
}

func TestRoute53DiscoveryErrorsAreFatal(t *testing.T) {
	const zones = "/2013-04-01/hostedzone"
	const dnssec = zones + "/" + testRoute53ZoneID + "/dnssec"
	for _, tc := range []struct {
		path, code string
		fatal      bool
	}{
		{"", "", false},
		{dnssec, "AccessDenied", true},
		{dnssec, "DNSSECNotFound", false},
		{"/2013-04-01/queryloggingconfig", "AccessDenied", true},
		{"/2013-04-01/queryloggingconfig", "NoSuchQueryLoggingConfig", false},
		{"/2013-04-01/delegationset", "AccessDenied", true},
		{"/2013-04-01/delegationset", "NoSuchDelegationSet", false},
	} {
		t.Run(tc.path+"="+tc.code, func(t *testing.T) {
			g := Route53Generator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == tc.path {
					return discoveryXML(403, "<ErrorResponse><Error><Code>"+tc.code+"</Code><Message>fixture</Message></Error></ErrorResponse>")
				}
				switch r.URL.Path {
				case zones:
					return discoveryXML(200, `<ListHostedZonesResponse><HostedZones>
						<HostedZone><Id>/hostedzone/ZPRIVATE</Id><Name>internal.</Name><Config><PrivateZone>true</PrivateZone></Config></HostedZone>
						<HostedZone><Id>/hostedzone/`+testRoute53ZoneID+`</Id><Name>example.</Name></HostedZone>
						</HostedZones><IsTruncated>false</IsTruncated></ListHostedZonesResponse>`)
				case zones + "/ZPRIVATE/dnssec":
					t.Error("AWS rejects GetDNSSEC for private zones")
				}
				return discoveryXML(200, "<Response><IsTruncated>false</IsTruncated></Response>")
			})}
			err := g.InitResources()
			if tc.fatal {
				var apiErr smithy.APIError
				if !errors.As(err, &apiErr) || apiErr.ErrorCode() != tc.code {
					t.Fatalf("expected %s, got %v", tc.code, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, resource := range g.Resources {
				got = append(got, resource.InstanceState.ID)
			}
			if want := []string{"ZPRIVATE", testRoute53ZoneID}; !slices.Equal(got, want) {
				t.Fatalf("zones = %v, want %v", got, want)
			}
		})
	}
}

func TestRoute53RejectsRepeatedMarkers(t *testing.T) {
	for name, load := range map[string]func(*route53SDKReader) error{
		"zones": func(svc *route53SDKReader) error {
			_, err := (&Route53Generator{}).createZonesResources(svc)
			return err
		},
		"health checks": func(svc *route53SDKReader) error {
			_, err := (Route53Generator{}).createHealthChecksResources(svc)
			return err
		},
		"query logs": func(svc *route53SDKReader) error {
			_, err := (Route53Generator{}).createQueryLogResources(svc)
			return err
		},
		"delegation sets": func(svc *route53SDKReader) error {
			_, err := (Route53Generator{}).createDelegationSetResources(svc)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			service := discoveryService(func(*http.Request) (*http.Response, error) {
				if calls++; calls > 2 {
					t.Fatal("repeated a marker")
				}
				return discoveryXML(200, "<Response><IsTruncated>true</IsTruncated><NextMarker>cycle</NextMarker><NextToken>cycle</NextToken></Response>")
			})
			cfg, err := service.generateConfig()
			if err != nil {
				t.Fatal(err)
			}
			if err := load((*route53SDKReader)(route53.NewFromConfig(cfg))); err == nil || !strings.Contains(err.Error(), "repeated continuation token") {
				t.Fatalf("accepted a repeated marker: %v", err)
			}
		})
	}
}

func TestRoute53ResourceIDs(t *testing.T) {
	if got, want := route53KeySigningKeyImportID(testRoute53ZoneID, "core-key"), testRoute53ZoneID+",core-key"; got != want {
		t.Fatalf("key signing key import ID = %q, want %q", got, want)
	}
	if got, want := cleanDelegationSetID("/delegationset/N1234567890"), "N1234567890"; got != want {
		t.Fatalf("delegation set ID = %q, want %q", got, want)
	}
}

func TestNewRoute53QueryLogResource(t *testing.T) {
	resource, ok := newRoute53QueryLogResource(route53types.QueryLoggingConfig{
		CloudWatchLogsLogGroupArn: aws.String(testRoute53LogGroupARN),
		HostedZoneId:              aws.String("/hostedzone/" + testRoute53ZoneID),
		Id:                        aws.String(testRoute53QueryLogID),
	})
	assertRoute53ResourceAttributes(t, resource, ok, route53QueryLogResourceType, testRoute53QueryLogID,
		[]string{"query_log", testRoute53ZoneID, testRoute53QueryLogID},
		map[string]string{
			"cloudwatch_log_group_arn": testRoute53LogGroupARN,
			"zone_id":                  testRoute53ZoneID,
		})

	if _, ok := newRoute53QueryLogResource(route53types.QueryLoggingConfig{HostedZoneId: aws.String(testRoute53ZoneID), Id: aws.String(testRoute53QueryLogID)}); ok {
		t.Fatal("query log with empty CloudWatch log group ARN should be skipped")
	}
}

func TestNewRoute53DelegationSetResource(t *testing.T) {
	resource, ok := newRoute53DelegationSetResource(route53types.DelegationSet{Id: aws.String("/delegationset/N1234567890")})
	assertRoute53ResourceAttributes(t, resource, ok, route53DelegationSetResourceType, "N1234567890",
		[]string{"delegation_set", "N1234567890"},
		map[string]string{})

	if _, ok := newRoute53DelegationSetResource(route53types.DelegationSet{}); ok {
		t.Fatal("delegation set with empty ID should be skipped")
	}
}

func TestNewRoute53HostedZoneDNSSECResource(t *testing.T) {
	resource, ok := newRoute53HostedZoneDNSSECResource(testRoute53ZoneID, &route53.GetDNSSECOutput{
		Status: &route53types.DNSSECStatus{ServeSignature: aws.String("SIGNING")},
	})
	assertRoute53ResourceAttributes(t, resource, ok, route53HostedZoneDNSSECResourceType, testRoute53ZoneID,
		[]string{"hosted_zone_dnssec", testRoute53ZoneID},
		map[string]string{
			"hosted_zone_id": testRoute53ZoneID,
			"signing_status": "SIGNING",
		})

	disabledResource, ok := newRoute53HostedZoneDNSSECResource(testRoute53ZoneID, &route53.GetDNSSECOutput{
		KeySigningKeys: []route53types.KeySigningKey{{Name: aws.String("core-key")}},
		Status:         &route53types.DNSSECStatus{ServeSignature: aws.String("NOT_SIGNING")},
	})
	assertRoute53ResourceAttributes(t, disabledResource, ok, route53HostedZoneDNSSECResourceType, testRoute53ZoneID,
		[]string{"hosted_zone_dnssec", testRoute53ZoneID},
		map[string]string{
			"hosted_zone_id": testRoute53ZoneID,
			"signing_status": "NOT_SIGNING",
		})

	if _, ok := newRoute53HostedZoneDNSSECResource(testRoute53ZoneID, &route53.GetDNSSECOutput{Status: &route53types.DNSSECStatus{ServeSignature: aws.String("NOT_SIGNING")}}); ok {
		t.Fatal("DNSSEC resource should skip non-signing hosted zones without key-signing keys")
	}
	if _, ok := newRoute53HostedZoneDNSSECResource("", &route53.GetDNSSECOutput{Status: &route53types.DNSSECStatus{ServeSignature: aws.String("SIGNING")}}); ok {
		t.Fatal("DNSSEC resource with empty zone ID should be skipped")
	}
}

func TestNewRoute53KeySigningKeyResource(t *testing.T) {
	resource, ok := newRoute53KeySigningKeyResource(testRoute53ZoneID, route53types.KeySigningKey{
		KmsArn: aws.String(testRoute53KMSKeyARN),
		Name:   aws.String("core-key"),
		Status: aws.String("ACTIVE"),
	})
	assertRoute53ResourceAttributes(t, resource, ok, route53KeySigningKeyResourceType, testRoute53ZoneID+",core-key",
		[]string{"key_signing_key", testRoute53ZoneID, "core-key"},
		map[string]string{
			"hosted_zone_id":             testRoute53ZoneID,
			"key_management_service_arn": testRoute53KMSKeyARN,
			"name":                       "core-key",
			"status":                     "ACTIVE",
		})

	if _, ok := newRoute53KeySigningKeyResource(testRoute53ZoneID, route53types.KeySigningKey{KmsArn: aws.String(testRoute53KMSKeyARN), Name: aws.String("core-key"), Status: aws.String("ACTION_NEEDED")}); ok {
		t.Fatal("key signing key with unsupported status should be skipped")
	}
	if _, ok := newRoute53KeySigningKeyResource(testRoute53ZoneID, route53types.KeySigningKey{Name: aws.String("core-key"), Status: aws.String("ACTIVE")}); ok {
		t.Fatal("key signing key with empty KMS ARN should be skipped")
	}
}

func TestRoute53PostConvertHookMultivalueRouting(t *testing.T) {
	const policy = "multivalue_answer_routing_policy"
	for _, tc := range []struct {
		name       string
		multivalue string
		identifier string
	}{
		{"simple", "false", ""},
		{"weighted", "false", "blue"},
		{"multivalue", "true", "east"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := terraformutils.NewResource("record", "record", route53RecordResourceType, "aws",
				map[string]string{policy: tc.multivalue, "set_identifier": tc.identifier}, nil, nil)
			record.Item = map[string]interface{}{policy: tc.multivalue}
			if tc.identifier != "" {
				record.Item["set_identifier"] = tc.identifier
			}
			if tc.name == "weighted" {
				record.Item["weighted_routing_policy"] = []interface{}{map[string]interface{}{"weight": "10"}}
			}
			var generator Route53Generator
			generator.Resources = []terraformutils.Resource{record}
			if err := generator.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			got := generator.Resources[0]
			if value, present := got.Item[policy]; present != (tc.multivalue == "true") || present && value != tc.multivalue {
				t.Errorf("unexpected routing policy in config: %v", got.Item)
			}
			if tc.identifier != "" && got.Item["set_identifier"] != tc.identifier {
				t.Errorf("lost set identifier: %v", got.Item)
			}
			if tc.name == "weighted" && got.Item["weighted_routing_policy"] == nil {
				t.Errorf("lost weighted policy: %v", got.Item)
			}
			if got.InstanceState.Attributes[policy] != tc.multivalue {
				t.Error("changed provider state")
			}
		})
	}
}

func TestRoute53PostConvertHookEscapesRemoteTemplates(t *testing.T) {
	const macro = "v=spf1 exists:%{i}._spf.example.com -all"
	record := terraformutils.NewResource("record", "record", route53RecordResourceType, "aws", map[string]string{"records.0": macro}, nil, nil)
	record.Item = map[string]any{"records": []any{macro}}
	check := terraformutils.NewSimpleResource("check", "check", route53HealthCheckResourceType, "aws", nil)
	check.Item = map[string]any{"search_string": "state=${ready}"}
	var generator Route53Generator
	generator.Resources = []terraformutils.Resource{record, check}
	if err := generator.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if got := record.Item["records"].([]any)[0]; got != "v=spf1 exists:%%{i}._spf.example.com -all" {
		t.Errorf("SPF macro = %q", got)
	}
	if got := check.Item["search_string"]; got != "state=$${ready}" {
		t.Errorf("search string = %q", got)
	}
	if record.InstanceState.Attributes["records.0"] != macro {
		t.Error("changed provider state")
	}
}

func TestRoute53PostConvertHookOmitsMissingEndpointSettings(t *testing.T) {
	check := func(kind, port, interval, failures string) terraformutils.Resource {
		r := terraformutils.NewSimpleResource(kind, kind, route53HealthCheckResourceType, "aws", nil)
		r.Item = map[string]any{"type": kind, "port": port, "request_interval": interval, "failure_threshold": failures}
		return r
	}
	calculated, endpoint := check("CALCULATED", "0", "0", "0"), check("TCP", "443", "30", "3")
	calculated.Item["child_healthchecks"] = []any{"endpoint"}
	calculated.Item["child_health_threshold"] = "0"
	var generator Route53Generator
	generator.Resources = []terraformutils.Resource{calculated, endpoint}
	if err := generator.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	// A calculated check with a zero threshold is always healthy.
	if len(calculated.Item) != 3 || calculated.Item["child_health_threshold"] != "0" {
		t.Errorf("calculated check = %v", calculated.Item)
	}
	if endpoint.Item["port"] != "443" || endpoint.Item["request_interval"] != "30" || endpoint.Item["failure_threshold"] != "3" {
		t.Errorf("endpoint check = %v", endpoint.Item)
	}
}

func TestRoute53PostConvertHookReplacesHostedZoneReferences(t *testing.T) {
	zone := terraformutils.NewResource(
		testRoute53ZoneID,
		"example_com",
		route53ZoneResourceType,
		"aws",
		map[string]string{"name": "example.com."},
		route53AllowEmptyValues,
		route53AdditionalFields,
	)
	queryLog, _ := newRoute53QueryLogResource(route53types.QueryLoggingConfig{
		CloudWatchLogsLogGroupArn: aws.String(testRoute53LogGroupARN),
		HostedZoneId:              aws.String(testRoute53ZoneID),
		Id:                        aws.String(testRoute53QueryLogID),
	})
	queryLog.Item = map[string]interface{}{"zone_id": testRoute53ZoneID}
	dnssec, _ := newRoute53HostedZoneDNSSECResource(testRoute53ZoneID, &route53.GetDNSSECOutput{
		Status: &route53types.DNSSECStatus{ServeSignature: aws.String("SIGNING")},
	})
	dnssec.Item = map[string]interface{}{"hosted_zone_id": testRoute53ZoneID}

	generator := Route53Generator{AWSService: AWSService{Service: terraformutils.Service{Resources: []terraformutils.Resource{zone, queryLog, dnssec}}}}
	if err := generator.PostConvertHook(); err != nil {
		t.Fatalf("PostConvertHook() error = %v", err)
	}
	want := "${aws_route53_zone." + zone.ResourceName + ".zone_id}"
	if got := generator.Resources[1].Item["zone_id"]; got != want {
		t.Fatalf("query log zone_id = %q, want %q", got, want)
	}
	if got := generator.Resources[2].Item["hosted_zone_id"]; got != want {
		t.Fatalf("DNSSEC hosted_zone_id = %q, want %q", got, want)
	}
}

func TestRoute53ResourceNameAvoidsSanitizedCollisions(t *testing.T) {
	left := terraformutils.TfSanitize(route53ResourceName("query_log", "a_b", "c"))
	right := terraformutils.TfSanitize(route53ResourceName("query_log", "a", "b_c"))
	if left == right {
		t.Fatalf("resource names collide: %q", left)
	}
}

func TestRoute53ResourceNotFound(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", want: false},
		{name: "typed DNSSEC not found", err: &route53types.DNSSECNotFound{}, want: true},
		{name: "typed hosted zone not found", err: &route53types.NoSuchHostedZone{}, want: true},
		{name: "generic query log not found", err: &smithy.GenericAPIError{Code: "NoSuchQueryLoggingConfig"}, want: true},
		{name: "wrapped delegation set not found", err: errors.Join(errors.New("lookup failed"), &route53types.NoSuchDelegationSet{}), want: true},
		{name: "access denied", err: &smithy.GenericAPIError{Code: "AccessDenied"}, want: false},
		{name: "generic", err: errors.New("boom"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := route53ResourceNotFound(tt.err); got != tt.want {
				t.Fatalf("not found = %t, want %t", got, tt.want)
			}
		})
	}
}

func assertRoute53ResourceAttributes(t *testing.T, resource terraformutils.Resource, ok bool, resourceType, resourceID string, nameParts []string, attributes map[string]string) {
	t.Helper()
	if !ok {
		t.Fatal("resource was skipped")
	}
	if resource.InstanceInfo.Type != resourceType {
		t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, resourceType)
	}
	if resource.InstanceState.ID != resourceID {
		t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, resourceID)
	}
	for key, want := range attributes {
		if got := resource.InstanceState.Attributes[key]; got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	wantName := terraformutils.TfSanitize(route53ResourceName(nameParts...))
	if resource.ResourceName != wantName {
		t.Fatalf("resource name = %q, want %q", resource.ResourceName, wantName)
	}
}
