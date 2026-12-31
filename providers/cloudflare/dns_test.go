// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
)

type dnsResponse struct {
	uri    string
	status int
	body   string
}

func discoverDNS(t *testing.T, responses ...dnsResponse) ([]terraformutils.Resource, error) {
	t.Helper()
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "")
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls > len(responses) || r.Method != http.MethodGet || r.URL.RequestURI() != responses[calls-1].uri {
			t.Errorf("unexpected call %d: %s %s", calls, r.Method, r.URL)
			http.Error(w, "unexpected request", http.StatusForbidden)
			return
		}
		response := responses[calls-1]
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(response.status)
		_, _ = w.Write([]byte(response.body))
	}))
	api, err := cf.NewWithAPIToken("test-token", cf.BaseURL(server.URL), cf.UsingRetryPolicy(0, 0, 0))
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	var g DNSGenerator
	err = g.loadDNS(t.Context(), api)
	server.Close()
	if calls != len(responses) {
		t.Fatalf("requests = %d, want %d", calls, len(responses))
	}
	return g.Resources, err
}

func TestDNSDiscoveryReusesListedZones(t *testing.T) {
	resources, err := discoverDNS(t,
		dnsResponse{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"id":"z1","name":"example.org"}],"result_info":{"page":1,"total_pages":2}}`},
		dnsResponse{"/zones?page=2&per_page=50", 200, `{"success":true,"result":[{"id":"z2","name":"example.net"}],"result_info":{"page":2,"total_pages":2}}`},
		dnsResponse{"/zones/z1/dns_records?page=1&per_page=100", 200, `{"success":true,"result":[{"id":"r1","type":"A","name":"a.example.org"}],"result_info":{"page":1,"total_pages":2}}`},
		dnsResponse{"/zones/z1/dns_records?page=2&per_page=100", 200, `{"success":true,"result":[{"id":"r2","type":"A","name":"b.example.org"}]}`},
		dnsResponse{"/zones/z2/dns_records?page=1&per_page=100", 200, `{"success":true,"result":[{"id":"r3","type":"A","name":"c.example.net"}]}`},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ id, zoneID, zoneName, recordName string }{
		{"z1", "z1", "example.org", ""},
		{"r1", "z1", "example.org", "a.example.org"},
		{"r2", "z1", "example.org", "b.example.org"},
		{"z2", "z2", "example.net", ""},
		{"r3", "z2", "example.net", "c.example.net"},
	}
	if len(resources) != len(want) {
		t.Fatalf("resources = %d, want %d", len(resources), len(want))
	}
	for i, w := range want {
		r := resources[i]
		state := r.InstanceState
		if state.ID != w.id {
			t.Fatalf("resource %d: got %s, want %s", i, state.ID, w.id)
		}
		if w.recordName == "" {
			if r.InstanceInfo.Type != "cloudflare_zone" || r.ResourceName != terraformutils.TfSanitize(w.zoneName) || state.Attributes["id"] != w.zoneID {
				t.Errorf("incorrect zone: %+v, %+v", r.InstanceInfo, state)
			}
			continue
		}
		if r.InstanceInfo.Type != "cloudflare_dns_record" || r.ResourceName != terraformutils.TfSanitize("A_"+w.zoneName+"_"+w.id) ||
			state.Attributes["zone_id"] != w.zoneID || state.Attributes["name"] != w.recordName || state.Meta["import_id"] != w.zoneID+"/"+w.id {
			t.Errorf("incorrect record: %+v, %+v", r.InstanceInfo, state)
		}
	}
}

func TestDNSDiscoveryIncompleteZone(t *testing.T) {
	missingName := dnsResponse{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"id":"z1"}]}`}
	resources, err := discoverDNS(t, missingName,
		dnsResponse{"/zones/z1", 200, `{"success":true,"result":{"id":"z1","name":"example.org"}}`},
		dnsResponse{"/zones/z1/dns_records?page=1&per_page=100", 200, `{"success":true,"result":[{"id":"r1","type":"A","name":"a.example.org"}]}`},
	)
	if err != nil || len(resources) != 2 || resources[0].ResourceName != terraformutils.TfSanitize("example.org") || resources[1].ResourceName != terraformutils.TfSanitize("A_example.org_r1") {
		t.Fatalf("expected zone and record named using zone details, got %+v, err %v", resources, err)
	}
	_, err = discoverDNS(t, missingName, dnsResponse{"/zones/z1", 200, `{"success":true,"result":{"id":"z2","name":"example.org"}}`})
	if err == nil || !strings.Contains(err.Error(), "invalid Cloudflare zone details") {
		t.Fatalf("expected mismatched zone error, got %v", err)
	}
	_, err = discoverDNS(t, dnsResponse{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"name":"example.org"}]}`})
	if err == nil || !strings.Contains(err.Error(), "no ID") {
		t.Fatalf("expected missing zone ID error, got %v", err)
	}
}

func TestDNSDiscoveryRejectsIncompleteResults(t *testing.T) {
	zones := dnsResponse{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"id":"z1","name":"example.org"}]}`}
	pageOne := dnsResponse{"/zones/z1/dns_records?page=1&per_page=100", 200, `{"success":true,"result":[{"id":"r1","name":"a.example.org","type":"A"}],"result_info":{"page":1,"total_pages":2,"total_count":2}}`}
	for _, body := range []string{
		`{"success":true}`,
		`{"success":true,"result":null}`,
		`{"success":true,"result":[]}`,
		`{"success":true,"result":[{"name":"b.example.org","type":"A"}]}`,
		`{"success":true,"result":[{"id":"r1","name":"a.example.org","type":"A"}]}`,
	} {
		resources, err := discoverDNS(t, zones, pageOne, dnsResponse{"/zones/z1/dns_records?page=2&per_page=100", 200, body})
		if err == nil || !strings.Contains(err.Error(), "zone z1") || len(resources) != 0 {
			t.Errorf("final page %s: got %d resources and %v, want incomplete zone error", body, len(resources), err)
		}
	}

	resources, err := discoverDNS(t, zones, dnsResponse{"/zones/z1/dns_records?page=1&per_page=100", 200, `{"success":true,"result":[],"result_info":{"count":0,"total_count":0}}`})
	if err != nil || len(resources) != 1 || resources[0].InstanceState.ID != "z1" {
		t.Fatalf("empty record list: got %d resources, error %v; want zone only", len(resources), err)
	}
}

func TestDNSDiscoveryRejectsRepeatedZone(t *testing.T) {
	resources, err := discoverDNS(t,
		dnsResponse{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"id":"z1","name":"example.org"}],"result_info":{"page":1,"total_pages":2}}`},
		dnsResponse{"/zones?page=2&per_page=50", 200, `{"success":true,"result":[{"id":"z1","name":"example.org"}]}`},
	)
	if err == nil || !strings.Contains(err.Error(), "duplicate Cloudflare zone ID") || len(resources) != 0 {
		t.Fatalf("got %d resources, error %v; want duplicate zone error without partial resources", len(resources), err)
	}
}

func TestDNSDiscoveryPropagatesFailures(t *testing.T) {
	const denied = `{"success":false,"errors":[{"code":1000,"message":"denied"}]}`
	for _, tc := range []struct {
		name      string
		responses []dnsResponse
		wantError string
	}{
		{"zones denied", []dnsResponse{
			{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"id":"z1","name":"example.org"}],"result_info":{"page":1,"total_pages":2}}`},
			{"/zones?page=2&per_page=50", 403, denied},
		}, "list Cloudflare zones"},
		{"second zone denied", []dnsResponse{
			{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"id":"z1","name":"example.org"},{"id":"z2","name":"example.net"}]}`},
			{"/zones/z1/dns_records?page=1&per_page=100", 200, `{"success":true,"result":[]}`},
			{"/zones/z2/dns_records?page=1&per_page=100", 403, denied},
		}, "list Cloudflare DNS records for zone z2"},
		{"detail denied", []dnsResponse{
			{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"id":"z1"}]}`},
			{"/zones/z1", 403, denied},
		}, "get Cloudflare zone z1"},
		{"records throttled", []dnsResponse{
			{"/zones?page=1&per_page=50", 200, `{"success":true,"result":[{"id":"z1","name":"example.org"}]}`},
			{"/zones/z1/dns_records?page=1&per_page=100", 200, `{"success":true,"result":[{"id":"r1"}],"result_info":{"page":1,"total_pages":2}}`},
			{"/zones/z1/dns_records?page=2&per_page=100", 429, `{"success":false,"errors":[{"code":1015,"message":"rate limited"}]}`},
		}, "list Cloudflare DNS records for zone z1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resources, err := discoverDNS(t, tc.responses...)
			if len(resources) != 0 || err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got %d resources, error %v; want no resources and %q", len(resources), err, tc.wantError)
			}
			var authErr *cf.AuthorizationError
			var limitErr *cf.TooManyRequestsError
			if tc.responses[len(tc.responses)-1].status == 403 {
				if !errors.As(err, &authErr) {
					t.Fatalf("expected authorization error, got %v", err)
				}
			} else if !errors.As(err, &limitErr) {
				t.Fatalf("expected throttling, got %v", err)
			}
		})
	}
}

// The provider accepts either the content or the data of a record.
func TestDNSRecordHasContentOrData(t *testing.T) {
	g := &DNSGenerator{}
	for _, data := range []any{nil, map[string]any{}, map[string]any{"flags": json.Number("0"), "tag": "issue", "port": nil}} {
		r := terraformutils.NewSimpleResource("one", "one", "cloudflare_dns_record", "cloudflare", nil)
		r.Item = map[string]any{"content": "value", "data": data}
		g.Resources = append(g.Resources, r)
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	for i, r := range g.Resources {
		data, _ := r.Item["data"].(map[string]any)
		if _, content := r.Item["content"]; content == (len(data) != 0) || (i == 2) == content {
			t.Errorf("record %d has the configuration %v", i, r.Item)
		}
	}
}
