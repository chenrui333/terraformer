// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

func TestCloudflareStorageDiscoveries(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		skip bool
	}{
		{"R2 not enabled", testCloudflareCodeError(10042), true},
		{"plan", testCloudflareCodeError(100129), true},
		{"denied", testCloudflareAuthorizationError("Authentication error"), false},
		{"other failure", errors.New("connection reset"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resources []terraformutils.Resource
			next := false
			fail := func() error {
				resources = append(resources, terraformutils.NewResource("partial", "partial", "cloudflare_queue", "cloudflare", nil, nil, nil))
				return tc.err
			}
			succeed := func() error { next = true; return nil }
			service, skips := &CloudflareService{}, &importreport.Skips{}
			service.CollectSkips(skips)
			err := service.runCloudflareStorageFamilyDiscoveries([]cloudflareStorageFamilyDiscovery{
				{name: "queues", account: "account", resources: &resources, discover: func() error { return tc.err }},
				{name: "nil discoverer"},
				{name: "buckets", account: "account", resources: &resources, discover: succeed},
			})
			if (err == nil) != tc.skip || next != tc.skip || len(resources) != 0 || (err != nil && !errors.Is(err, tc.err)) {
				t.Errorf("family error = %v, continued = %t, resources = %d", err, next, len(resources))
			}
			if got := skips.All(); (len(got) == 1 && got[0] == importreport.Skip{Reason: importreport.ReasonUnavailable, Lists: 1}) != tc.skip {
				t.Errorf("counted %v", got)
			}
			if err := new(CloudflareService).runCloudflareStorageFamilyDiscoveries([]cloudflareStorageFamilyDiscovery{
				{name: "queues", account: "account", resources: &resources, discover: fail},
			}); !errors.Is(err, tc.err) || len(resources) != 0 {
				t.Errorf("failure after adding a resource = %v, resources = %d", err, len(resources))
			}
			next = false
			err = new(CloudflareService).runCloudflareStorageChildDiscoveries([]cloudflareStorageChildDiscovery{
				{name: "consumers", parent: "queue", discover: fail},
				{name: "nil discoverer"},
				{name: "lifecycle", parent: "bucket", discover: succeed},
			})
			if (err == nil) != tc.skip || next != tc.skip {
				t.Errorf("child error = %v, continued = %t", err, next)
			}
		})
	}
}

func testCloudflareCodeError(code int) error {
	err := cf.NewAuthorizationError(&cf.Error{Errors: []cf.ResponseInfo{{Code: code, Message: "refused"}}})
	return &err
}

func TestCloudflareUnsupportedJurisdictionError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{testCloudflareAuthorizationError("The FedRAMP jurisdiction is not enabled for this account"), true},
		{testCloudflareForbiddenError("jurisdiction not supported"), true},
		{testCloudflareRequestError("invalid jurisdiction"), true},
		{testCloudflareNotFoundError("jurisdiction not found"), true},
		{testCloudflareAuthorizationError("Authentication error"), false},
		{testCloudflareAuthorizationError("permission not enabled"), false},
		{errors.New("jurisdiction not supported"), false},
	} {
		if got := cloudflareUnsupportedJurisdictionError(fmt.Errorf("list: %w", tc.err)); got != tc.want {
			t.Errorf("cloudflareUnsupportedJurisdictionError(%v) = %t, want %t", tc.err, got, tc.want)
		}
	}
}

// An account without one jurisdiction must keep the buckets of the others.
func TestR2JurisdictionRefusals(t *testing.T) {
	for _, tc := range []struct {
		jurisdiction, body string
		skip               bool
	}{
		{"fedramp", `{"success":false,"errors":[{"code":10042,"message":"refused"}]}`, true},
		{"fedramp", `{"success":false,"errors":[{"code":1,"message":"jurisdiction not supported"}]}`, true},
		{"fedramp", `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`, false},
		{"default", `{"success":false,"errors":[{"code":10042,"message":"refused"}]}`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(tc.body))
		}))
		api, err := cf.NewWithAPIToken("test-token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := new(CloudflareService).listR2BucketsInJurisdiction(t.Context(), api, "account", tc.jurisdiction); (err == nil) != tc.skip {
			t.Errorf("%s %s: error = %v, want skip %t", tc.jurisdiction, tc.body, err, tc.skip)
		}
		server.Close()
	}
}

// The default jurisdiction answers, then the second EU page is refused with
// words that would excuse a first request.
func TestR2LaterPageFailureStopsImport(t *testing.T) {
	bucket := `{"name":"one"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Query().Get("cursor") != "":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":1,"message":"jurisdiction not enabled"}]}`))
		case r.Header.Get("cf-r2-jurisdiction") == "eu":
			_, _ = fmt.Fprintf(w, `{"success":true,"result":{"buckets":[%s]},"result_info":{"cursor":"next"}}`,
				strings.TrimSuffix(strings.Repeat(bucket+",", cloudflarePageSize), ","))
		default:
			_, _ = w.Write([]byte(`{"success":true,"result":{"buckets":[]}}`))
		}
	}))
	defer server.Close()
	api, err := cf.NewWithAPIToken("test-token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	g := &StorageGenerator{}
	err = new(CloudflareService).runCloudflareStorageFamilyDiscoveries([]cloudflareStorageFamilyDiscovery{{
		name: "R2 buckets", account: "account", resources: &g.Resources,
		discover: func() error { return g.appendR2BucketResources(t.Context(), api, "account") },
	}})
	if !errors.Is(err, errCloudflareIncomplete) {
		t.Errorf("error = %v, want an incomplete list", err)
	}
}

// A bucket name is unique only within its jurisdiction. The provider still
// uses the bare name as the ID. The functional fixture cloudflare_shared_ids
// also covers the refresh and the cleanup after it.
func TestR2BucketsShareNamesAcrossJurisdictions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/r2/buckets") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":1,"message":"not found"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"result":{"buckets":[{"name":"logs"}]}}`))
	}))
	defer server.Close()
	api, err := cf.NewWithAPIToken("test-token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	g := &StorageGenerator{}
	g.SetProviderName("cloudflare")
	if err := g.ParseFilters([]string{"r2_bucket=logs"}); err != nil {
		t.Fatal(err)
	}
	if err := g.appendR2BucketResources(t.Context(), api, "account"); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	addresses := map[string]bool{}
	for _, r := range g.Resources {
		addresses[r.InstanceInfo.Id] = true
	}
	if len(g.Resources) != len(r2BucketJurisdictions) || len(addresses) != len(g.Resources) {
		t.Errorf("kept %d buckets at %d addresses, want one per jurisdiction", len(g.Resources), len(addresses))
	}
}

func TestNewCloudflareQueueConsumerResource(t *testing.T) {
	queue := cf.Queue{ID: "queue-id", Name: "orders"}
	consumer := cloudflareQueueConsumer{
		ConsumerID:      "consumer-id",
		DeadLetterQueue: "orders-dlq",
		ScriptName:      "consumer-worker",
		Type:            "worker",
	}

	resource, ok := newCloudflareQueueConsumerResource("account-id", queue, consumer)
	if !ok {
		t.Fatal("expected queue consumer resource")
	}
	if resource.InstanceInfo.Type != "cloudflare_queue_consumer" {
		t.Fatalf("resource type = %q, want cloudflare_queue_consumer", resource.InstanceInfo.Type)
	}
	assertCloudflarePreservesID(t, resource)
	attributes := resource.InstanceState.Attributes
	for key, want := range map[string]string{
		"account_id":        "account-id",
		"consumer_id":       "consumer-id",
		"dead_letter_queue": "orders-dlq",
		"queue_id":          "queue-id",
		"script_name":       "consumer-worker",
		"type":              "worker",
	} {
		if got := attributes[key]; got != want {
			t.Fatalf("attribute %s = %q, want %q", key, got, want)
		}
	}
}

func TestNewCloudflareQueueConsumerResourceSkipsMalformedConsumers(t *testing.T) {
	queue := cf.Queue{ID: "queue-id", Name: "orders"}
	for name, consumer := range map[string]cloudflareQueueConsumer{
		"missing consumer id": {Type: "worker"},
		"missing type":        {ConsumerID: "consumer-id"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := newCloudflareQueueConsumerResource("account-id", queue, consumer); ok {
				t.Fatal("expected malformed consumer to be skipped")
			}
		})
	}
	if _, ok := newCloudflareQueueConsumerResource("account-id", cf.Queue{}, cloudflareQueueConsumer{ConsumerID: "consumer-id", Type: "worker"}); ok {
		t.Fatal("expected consumer without parent queue ID to be skipped")
	}
}

func TestNewCloudflareR2BucketConfigResourcePreservesID(t *testing.T) {
	resource := newCloudflareR2BucketConfigResource("account-id", "bucket-name", "eu", "cloudflare_r2_bucket_cors")
	if resource.InstanceInfo.Type != "cloudflare_r2_bucket_cors" {
		t.Fatalf("resource type = %q, want cloudflare_r2_bucket_cors", resource.InstanceInfo.Type)
	}
	assertCloudflarePreservesID(t, resource)
}

func TestNewCloudflareR2BucketEventNotificationResource(t *testing.T) {
	resource, ok := newCloudflareR2BucketEventNotificationResource(
		"account-id",
		"bucket-name",
		"eu",
		cloudflareR2BucketEventNotificationQueue{
			QueueID:   "queue-id",
			QueueName: "orders",
			Rules: []cloudflareR2BucketEventNotificationRule{
				{Description: "ignore empty actions"},
				{
					Actions:     []string{"PutObject", "DeleteObject"},
					Description: "objects",
					Prefix:      "in/",
					Suffix:      ".json",
				},
			},
		},
	)
	if !ok {
		t.Fatal("expected event notification resource")
	}
	assertCloudflarePreservesID(t, resource)
	attributes := resource.InstanceState.Attributes
	for key, want := range map[string]string{
		"account_id":          "account-id",
		"bucket_name":         "bucket-name",
		"jurisdiction":        "eu",
		"queue_id":            "queue-id",
		"queue_name":          "orders",
		"rules.#":             "1",
		"rules.0.actions.#":   "2",
		"rules.0.actions.0":   "PutObject",
		"rules.0.actions.1":   "DeleteObject",
		"rules.0.description": "objects",
		"rules.0.prefix":      "in/",
		"rules.0.suffix":      ".json",
	} {
		if got := attributes[key]; got != want {
			t.Fatalf("attribute %s = %q, want %q", key, got, want)
		}
	}
}

func TestNewCloudflareR2BucketEventNotificationResourceSkipsEmptyRules(t *testing.T) {
	queue := cloudflareR2BucketEventNotificationQueue{
		QueueID: "queue-id",
		Rules:   []cloudflareR2BucketEventNotificationRule{{Description: "no actions"}},
	}
	if _, ok := newCloudflareR2BucketEventNotificationResource("account-id", "bucket-name", "default", queue); ok {
		t.Fatal("expected event notification without actionable rules to be skipped")
	}
	if _, ok := newCloudflareR2BucketEventNotificationResource("account-id", "bucket-name", "default", cloudflareR2BucketEventNotificationQueue{}); ok {
		t.Fatal("expected event notification without queue ID to be skipped")
	}
}

func TestNewCloudflareR2CustomDomainResource(t *testing.T) {
	resource, ok := newCloudflareR2CustomDomainResource(
		"account-id",
		"bucket-name",
		"default",
		cloudflareR2CustomDomain{
			Ciphers:  []string{"TLS_AES_128_GCM_SHA256"},
			Domain:   "assets.example.com",
			Enabled:  true,
			MinTLS:   "1.2",
			ZoneID:   "zone-id",
			ZoneName: "example.com",
		},
	)
	if !ok {
		t.Fatal("expected custom domain resource")
	}
	assertCloudflarePreservesID(t, resource)
	attributes := resource.InstanceState.Attributes
	for key, want := range map[string]string{
		"account_id":   "account-id",
		"bucket_name":  "bucket-name",
		"ciphers.#":    "1",
		"ciphers.0":    "TLS_AES_128_GCM_SHA256",
		"domain":       "assets.example.com",
		"enabled":      "true",
		"jurisdiction": "default",
		"min_tls":      "1.2",
		"zone_id":      "zone-id",
		"zone_name":    "example.com",
	} {
		if got := attributes[key]; got != want {
			t.Fatalf("attribute %s = %q, want %q", key, got, want)
		}
	}
}

func TestNewCloudflareR2CustomDomainResourceRequiresZoneID(t *testing.T) {
	if _, ok := newCloudflareR2CustomDomainResource("account-id", "bucket-name", "default", cloudflareR2CustomDomain{Domain: "assets.example.com"}); ok {
		t.Fatal("expected custom domain without zone ID to be skipped")
	}
}

func TestNewCloudflareR2DataCatalogResource(t *testing.T) {
	resource, ok := newCloudflareR2DataCatalogResource(
		"account-id",
		"input-bucket",
		cloudflareR2DataCatalog{Bucket: "catalog-bucket", ID: "catalog-id", Status: "active"},
	)
	if !ok {
		t.Fatal("expected active data catalog resource")
	}
	if resource.InstanceState.ID != "catalog-id" {
		t.Fatalf("state ID = %q, want catalog-id", resource.InstanceState.ID)
	}
	if got := resource.InstanceState.Attributes["bucket_name"]; got != "catalog-bucket" {
		t.Fatalf("bucket_name = %q, want catalog-bucket", got)
	}
	if got := resource.InstanceState.Meta["import_id"]; got != "account-id/catalog-bucket" {
		t.Fatalf("import_id = %v, want account-id/catalog-bucket", got)
	}
}

func TestNewCloudflareR2DataCatalogResourceSkipsInactiveCatalog(t *testing.T) {
	if _, ok := newCloudflareR2DataCatalogResource("account-id", "bucket-name", cloudflareR2DataCatalog{Status: "inactive"}); ok {
		t.Fatal("expected inactive data catalog to be skipped")
	}
}

func assertCloudflarePreservesID(t *testing.T, resource terraformutils.Resource) {
	t.Helper()

	preserveID, ok := resource.InstanceState.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh].(bool)
	if !ok || !preserveID {
		t.Fatalf("preserve ID metadata = %#v, want true", resource.InstanceState.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh])
	}
}
