// SPDX-License-Identifier: Apache-2.0

package cloudflarev7

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestRawPreservesQueryStringAndAuthHeader(t *testing.T) {
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/accounts/account-123/workers/workers" {
			t.Fatalf("path = %q, want /accounts/account-123/workers/workers", r.URL.Path)
		}
		if got := r.URL.Query().Get("page"); got != "2" {
			t.Fatalf("page query = %q, want 2", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Fatalf("Authorization = %q, want Bearer test-token", got)
		}
		writeTestResponse(t, w, []map[string]string{{"id": "worker-1"}}, map[string]int{
			"page":        2,
			"per_page":    50,
			"total_pages": 2,
		})
	}))

	response, err := api.Raw(context.Background(), http.MethodGet, "/accounts/account-123/workers/workers?page=2&per_page=50", nil, nil)
	if err != nil {
		t.Fatalf("Raw() error = %v", err)
	}
	if response.ResultInfo == nil || response.ResultInfo.Page != 2 {
		t.Fatalf("ResultInfo = %#v, want page 2", response.ResultInfo)
	}
}

func TestListCertificateAuthoritiesHostnameAssociationsAcceptsWrappedResult(t *testing.T) {
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zones/zone-123/certificate_authorities/hostname_associations" {
			t.Fatalf("path = %q, want hostname association path", r.URL.Path)
		}
		if got := r.URL.Query().Get("mtls_certificate_id"); got != "cert-123" {
			t.Fatalf("mtls_certificate_id = %q, want cert-123", got)
		}
		writeTestResponse(t, w, map[string][]string{
			"hostnames": {"api.example.com", "admin.example.com"},
		}, nil)
	}))

	hostnames, err := api.ListCertificateAuthoritiesHostnameAssociations(
		context.Background(),
		ZoneIdentifier("zone-123"),
		ListCertificateAuthoritiesHostnameAssociationsParams{MTLSCertificateID: "cert-123"},
	)
	if err != nil {
		t.Fatalf("ListCertificateAuthoritiesHostnameAssociations() error = %v", err)
	}
	if got, want := len(hostnames), 2; got != want {
		t.Fatalf("hostname count = %d, want %d", got, want)
	}
	if hostnames[0] != "api.example.com" || hostnames[1] != "admin.example.com" {
		t.Fatalf("hostnames = %#v, want wrapped hostnames", hostnames)
	}
}

func TestRawMapsHTTPErrorToTypedCloudflareError(t *testing.T) {
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		writeTestResponse(t, w, nil, nil, ResponseInfo{Message: "missing permission"})
	}))

	_, err := api.Raw(context.Background(), http.MethodGet, "/accounts/account-123/forbidden", nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	var authorizationErr *AuthorizationError
	if !errors.As(err, &authorizationErr) {
		t.Fatalf("error type = %T, want *AuthorizationError", err)
	}
	if got := authorizationErr.ErrorMessages(); len(got) != 1 || got[0] != "missing permission" {
		t.Fatalf("ErrorMessages() = %#v, want missing permission", got)
	}
}

func TestResultInfoHasMorePagesUsesTotalCountFallback(t *testing.T) {
	for _, tt := range []struct {
		name string
		info ResultInfo
		want bool
	}{
		{
			name: "more pages from total count",
			info: ResultInfo{Page: 1, PerPage: 100, Total: new(101)},
			want: true,
		},
		{
			name: "last page from total count",
			info: ResultInfo{Page: 2, PerPage: 100, Total: new(101)},
			want: false,
		},
		{
			name: "total pages wins",
			info: ResultInfo{Page: 1, PerPage: 100, TotalPages: 1, Total: new(101)},
			want: false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.info.HasMorePages(); got != tt.want {
				t.Fatalf("HasMorePages() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestAutoPaginationRejectsStalledPages(t *testing.T) {
	for _, tc := range []struct {
		name    string
		infos   []ResultInfo
		wantErr string
	}{
		{"same page", []ResultInfo{{Page: 1, TotalPages: 3}, {Page: 1, TotalPages: 3}}, "requested page 2, got 1"},
		{"missing page number", []ResultInfo{{TotalPages: 2}}, "incomplete"},
		{"lost continuation", []ResultInfo{{Page: 1, TotalPages: 3}, {}}, "incomplete"},
		{"changed total", []ResultInfo{{Page: 1, PerPage: 1, Total: new(2)}, {Page: 2, Total: new(3)}}, "incomplete"},
		{"wrong page count", []ResultInfo{{Page: 1, Count: new(2)}}, "incomplete"},
		{"zero page count", []ResultInfo{{Page: 1, Count: new(0)}}, "incomplete"},
		{"zero total", []ResultInfo{{Page: 1, Total: new(0)}}, "incomplete"},
		{"same cursor", []ResultInfo{{Cursor: "a"}, {Cursor: "a"}}, "repeated cursor"},
		{"cursor cycle", []ResultInfo{{Cursor: "a"}, {Cursors: ResultInfoCursors{After: "b"}}, {Cursor: "a"}}, "repeated cursor"},
	} {
		for _, path := range []string{"/zones", "/zones/z1/dns_records"} {
			t.Run(tc.name+path, func(t *testing.T) {
				calls := 0
				api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls++
					if calls > len(tc.infos) || r.URL.Path != path {
						t.Errorf("unexpected call %d to %s", calls, r.URL)
						http.Error(w, "unexpected request", http.StatusBadRequest)
						return
					}
					writeTestResponse(t, w, []Zone{{ID: "first"}}, tc.infos[calls-1])
				}))
				var err error
				var count int
				if path == "/zones" {
					var zones []Zone
					zones, err = api.ListZones(t.Context())
					count = len(zones)
				} else {
					var records []DNSRecord
					records, _, err = api.ListDNSRecords(t.Context(), ZoneIdentifier("z1"), ListDNSRecordsParams{})
					count = len(records)
				}
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || calls != len(tc.infos) || count != 0 {
					t.Fatalf("got %d results, %d calls, error %v; want no results, %d calls, error containing %q", count, calls, err, len(tc.infos), tc.wantErr)
				}
			})
		}
	}
}

func TestListDNSRecordsMissingLateCursorMetadata(t *testing.T) {
	for _, tc := range []struct {
		name  string
		total *int
		ok    bool
	}{
		{"unknown inventory size", nil, false},
		{"known truncation", new(4), false},
		{"all items accounted for", new(3), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				cursors := [...]string{"", "first", "second"}
				if calls > len(cursors) || r.URL.Query().Get("cursor") != cursors[calls-1] {
					t.Errorf("unexpected request %d: %s", calls, r.URL)
					http.Error(w, "unexpected cursor", http.StatusBadRequest)
					return
				}
				switch calls {
				case 1:
					writeTestResponse(t, w, []DNSRecord{{ID: "one"}}, ResultInfo{Cursor: "first", Total: tc.total, PerPage: 1})
				case 2:
					writeTestResponse(t, w, []DNSRecord{{ID: "two"}}, ResultInfo{Cursor: "second"})
				case 3:
					writeTestResponse(t, w, []DNSRecord{{ID: "three"}}, nil)
				}
			}))
			records, _, err := api.ListDNSRecords(t.Context(), ZoneIdentifier("z1"), ListDNSRecordsParams{})
			if calls != 3 {
				t.Fatalf("requests = %d, want 3", calls)
			}
			if tc.ok {
				if err != nil || len(records) != 3 || records[2].ID != "three" {
					t.Fatalf("expected complete inventory, got %v, %v", records, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "incomplete") || len(records) != 0 {
				t.Fatalf("expected incomplete inventory error and no records, got %v, %v", records, err)
			}
		})
	}
}

func TestListDNSRecordsKeepsFiltersAcrossCursors(t *testing.T) {
	var queries []string
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query().Encode())
		switch len(queries) {
		case 1:
			writeTestResponse(t, w, []DNSRecord{{ID: "first"}}, ResultInfo{Cursors: ResultInfoCursors{After: "next"}})
		case 2:
			writeTestResponse(t, w, []DNSRecord{{ID: "last"}}, ResultInfo{Count: new(1)})
		default:
			http.Error(w, "unexpected page", http.StatusBadRequest)
		}
	}))
	records, _, err := api.ListDNSRecords(t.Context(), ZoneIdentifier("z1"), ListDNSRecordsParams{Type: "A", Name: "a.example.org"})
	if err != nil || len(records) != 2 || records[0].ID != "first" || records[1].ID != "last" {
		t.Fatalf("expected both records, got %+v, error %v", records, err)
	}
	want := []string{"name=a.example.org&page=1&per_page=100&type=A", "cursor=next&name=a.example.org&per_page=100&type=A"}
	if !reflect.DeepEqual(queries, want) {
		t.Fatalf("queries = %v, want %v", queries, want)
	}
}

func TestListDNSRecordsAutoPaginatesWhenPaginationOmitted(t *testing.T) {
	pages := make([]string, 0, 2)
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zones/zone-123/dns_records" {
			t.Fatalf("path = %q, want DNS records path", r.URL.Path)
		}
		page := r.URL.Query().Get("page")
		if page == "" {
			page = "1"
		}
		pages = append(pages, page)
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Fatalf("per_page query = %q, want 100", got)
		}

		switch page {
		case "1":
			pageRecords := make([]DNSRecord, 100)
			for i := range pageRecords {
				pageRecords[i] = DNSRecord{ID: "record-" + strconv.Itoa(i+1), Name: "a.example.com", Type: "A"}
			}
			writeTestResponse(t, w, pageRecords, map[string]int{
				"page":        1,
				"per_page":    100,
				"total_count": 101,
			})
		case "2":
			writeTestResponse(t, w, []DNSRecord{{ID: "record-101", Name: "b.example.com", Type: "A"}}, map[string]int{
				"page":        2,
				"per_page":    100,
				"total_count": 101,
			})
		default:
			t.Fatalf("unexpected page query %q", page)
		}
	}))

	records, info, err := api.ListDNSRecords(context.Background(), ZoneIdentifier("zone-123"), ListDNSRecordsParams{})
	if err != nil {
		t.Fatalf("ListDNSRecords() error = %v", err)
	}
	if got, want := len(records), 101; got != want {
		t.Fatalf("record count = %d, want %d", got, want)
	}
	if records[0].ID != "record-1" || records[100].ID != "record-101" {
		t.Fatalf("records = %#v, want records from both pages", records)
	}
	if info == nil || info.Page != 2 {
		t.Fatalf("ResultInfo = %#v, want final page 2", info)
	}
	if got, want := len(pages), 2; got != want {
		t.Fatalf("request count = %d, want %d", got, want)
	}
}

func TestListDNSRecordsDoesNotAutoPaginateWhenPaginationExplicit(t *testing.T) {
	requestCount := 0
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		if got := r.URL.Query().Get("page"); got != "1" {
			t.Fatalf("page query = %q, want 1", got)
		}
		if got := r.URL.Query().Get("per_page"); got != "1" {
			t.Fatalf("per_page query = %q, want 1", got)
		}
		writeTestResponse(t, w, []DNSRecord{{ID: "record-1", Name: "a.example.com", Type: "A"}}, map[string]int{
			"page":        1,
			"per_page":    1,
			"total_pages": 2,
		})
	}))

	records, info, err := api.ListDNSRecords(
		context.Background(),
		ZoneIdentifier("zone-123"),
		ListDNSRecordsParams{ResultInfo: ResultInfo{Page: 1, PerPage: 1}},
	)
	if err != nil {
		t.Fatalf("ListDNSRecords() error = %v", err)
	}
	if got, want := len(records), 1; got != want {
		t.Fatalf("record count = %d, want %d", got, want)
	}
	if info == nil || !info.HasMorePages() {
		t.Fatalf("ResultInfo = %#v, want single explicit page result with more pages", info)
	}
	if requestCount != 1 {
		t.Fatalf("request count = %d, want 1", requestCount)
	}
}

func TestListDNSRecordsDoesNotForcePageForExplicitCursor(t *testing.T) {
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("page"); got != "" {
			t.Fatalf("page query = %q, want empty for cursor pagination", got)
		}
		if got := r.URL.Query().Get("after"); got != "cursor-after" {
			t.Fatalf("after query = %q, want cursor-after", got)
		}
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Fatalf("per_page query = %q, want 100", got)
		}
		writeTestResponse(t, w, []DNSRecord{{ID: "record-1", Name: "a.example.com", Type: "A"}}, nil)
	}))

	records, _, err := api.ListDNSRecords(
		context.Background(),
		ZoneIdentifier("zone-123"),
		ListDNSRecordsParams{ResultInfo: ResultInfo{Cursors: ResultInfoCursors{After: "cursor-after"}}},
	)
	if err != nil {
		t.Fatalf("ListDNSRecords() error = %v", err)
	}
	if got, want := len(records), 1; got != want {
		t.Fatalf("record count = %d, want %d", got, want)
	}
}

func TestListZonesAutoPaginatesWhenNamesOmitted(t *testing.T) {
	pages := make([]string, 0, 2)
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zones" {
			t.Fatalf("path = %q, want /zones", r.URL.Path)
		}
		if got := r.URL.Query().Get("per_page"); got != "50" {
			t.Fatalf("per_page query = %q, want 50", got)
		}
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		switch page {
		case "1":
			writeTestResponse(t, w, []Zone{{ID: "zone-1", Name: "example.com"}}, map[string]int{
				"page":        1,
				"per_page":    50,
				"total_pages": 2,
			})
		case "2":
			writeTestResponse(t, w, []Zone{{ID: "zone-2", Name: "example.org"}}, map[string]int{
				"page":        2,
				"per_page":    50,
				"total_pages": 2,
			})
		default:
			t.Fatalf("unexpected page query %q", page)
		}
	}))

	zones, err := api.ListZones(context.Background())
	if err != nil {
		t.Fatalf("ListZones() error = %v", err)
	}
	if got, want := len(zones), 2; got != want {
		t.Fatalf("zone count = %d, want %d", got, want)
	}
	if zones[0].ID != "zone-1" || zones[1].ID != "zone-2" {
		t.Fatalf("zones = %#v, want both pages", zones)
	}
	if got, want := len(pages), 2; got != want {
		t.Fatalf("request count = %d, want %d", got, want)
	}
}

func TestFirewallListMethodsAutoPaginateWhenPaginationOmitted(t *testing.T) {
	requests := map[string][]string{}
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("per_page"); got != "50" {
			t.Fatalf("per_page query = %q, want 50", got)
		}
		page := r.URL.Query().Get("page")
		requests[r.URL.Path] = append(requests[r.URL.Path], page)
		var result []map[string]string
		switch page {
		case "1":
			result = []map[string]string{{"id": "first"}}
		case "2":
			result = []map[string]string{{"id": "second"}}
		default:
			t.Fatalf("unexpected page query %q for %s", page, r.URL.Path)
		}
		writeTestResponse(t, w, result, map[string]int{
			"page":        mustAtoi(t, page),
			"per_page":    50,
			"total_pages": 2,
		})
	}))

	lockdowns, info, err := api.ListZoneLockdowns(context.Background(), ZoneIdentifier("zone-123"), LockdownListParams{})
	if err != nil {
		t.Fatalf("ListZoneLockdowns() error = %v", err)
	}
	if got, want := len(lockdowns), 2; got != want || lockdowns[0].ID != "first" || lockdowns[1].ID != "second" {
		t.Fatalf("lockdowns = %#v, want both pages", lockdowns)
	}
	if info == nil || info.Page != 2 {
		t.Fatalf("lockdown ResultInfo = %#v, want page 2", info)
	}

	filters, info, err := api.Filters(context.Background(), ZoneIdentifier("zone-123"), FilterListParams{})
	if err != nil {
		t.Fatalf("Filters() error = %v", err)
	}
	if got, want := len(filters), 2; got != want || filters[0].ID != "first" || filters[1].ID != "second" {
		t.Fatalf("filters = %#v, want both pages", filters)
	}
	if info == nil || info.Page != 2 {
		t.Fatalf("filters ResultInfo = %#v, want page 2", info)
	}

	rules, info, err := api.FirewallRules(context.Background(), ZoneIdentifier("zone-123"), FirewallRuleListParams{})
	if err != nil {
		t.Fatalf("FirewallRules() error = %v", err)
	}
	if got, want := len(rules), 2; got != want || rules[0].ID != "first" || rules[1].ID != "second" {
		t.Fatalf("firewall rules = %#v, want both pages", rules)
	}
	if info == nil || info.Page != 2 {
		t.Fatalf("firewall rules ResultInfo = %#v, want page 2", info)
	}

	for _, path := range []string{
		"/zones/zone-123/firewall/lockdowns",
		"/zones/zone-123/filters",
		"/zones/zone-123/firewall/rules",
	} {
		if got := requests[path]; len(got) != 2 || got[0] != "1" || got[1] != "2" {
			t.Fatalf("requests[%s] = %#v, want pages 1 and 2", path, got)
		}
	}
}

func rateLimitPage(first, count int) []RateLimit {
	limits := make([]RateLimit, count)
	for i := range limits {
		limits[i].ID = "limit-" + strconv.Itoa(first+i)
	}
	return limits
}

func TestListAllRateLimitsRejectsIncompleteInventory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		infos []*ResultInfo
	}{
		{"contradictory count", []*ResultInfo{{Page: 1, Count: new(0)}}},
		{"too few results", []*ResultInfo{{Page: 1, TotalPages: 2, Total: new(3)}, {Page: 2}}},
		{"lost metadata", []*ResultInfo{{Page: 1, PerPage: 1}, nil}},
		{"repeated page", []*ResultInfo{{Page: 1, PerPage: 1}, {Page: 1, PerPage: 1}}},
		{"cursor cycle", []*ResultInfo{{Cursor: "next"}, {Cursor: "next"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				if calls > len(tc.infos) {
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				writeTestResponse(t, w, rateLimitPage(calls, 1), tc.infos[calls-1])
			}))
			limits, err := api.ListAllRateLimits(t.Context(), "zone-123")
			if err == nil || len(limits) != 0 || calls != len(tc.infos) {
				t.Fatalf("got %d limits, %d calls and error %v; want no limits and a pagination error after %d calls", len(limits), calls, err, len(tc.infos))
			}
		})
	}
}

func TestListAllRateLimitsPaginatesUntilShortPage(t *testing.T) {
	pages := make([]string, 0, 2)
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/zones/zone-123/rate_limits" {
			t.Fatalf("path = %q, want rate limits path", r.URL.Path)
		}
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Fatalf("per_page query = %q, want 100", got)
		}
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		switch page {
		case "1":
			writeTestResponse(t, w, rateLimitPage(1, 100), map[string]int{
				"count":    100,
				"page":     1,
				"per_page": 100,
			})
		case "2":
			writeTestResponse(t, w, rateLimitPage(101, 1), map[string]int{
				"count":    1,
				"page":     2,
				"per_page": 100,
			})
		default:
			t.Fatalf("unexpected page query %q", page)
		}
	}))

	limits, err := api.ListAllRateLimits(context.Background(), "zone-123")
	if err != nil {
		t.Fatalf("ListAllRateLimits() error = %v", err)
	}
	if got, want := len(limits), 101; got != want {
		t.Fatalf("rate limit count = %d, want %d", got, want)
	}
	if limits[0].ID != "limit-1" || limits[100].ID != "limit-101" {
		t.Fatalf("rate limits = %#v, want both pages", limits)
	}
	if got, want := len(pages), 2; got != want {
		t.Fatalf("request count = %d, want %d", got, want)
	}
}

func TestListAllRateLimitsUsesPaginationMetadata(t *testing.T) {
	pages := make([]string, 0, 2)
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		switch page {
		case "1":
			writeTestResponse(t, w, rateLimitPage(1, 100), map[string]int{
				"count":       100,
				"page":        1,
				"per_page":    100,
				"total_count": 200,
				"total_pages": 2,
			})
		case "2":
			writeTestResponse(t, w, rateLimitPage(101, 100), map[string]int{
				"count":       100,
				"page":        2,
				"per_page":    100,
				"total_count": 200,
				"total_pages": 2,
			})
		default:
			t.Fatalf("unexpected page query %q", page)
		}
	}))

	limits, err := api.ListAllRateLimits(context.Background(), "zone-123")
	if err != nil {
		t.Fatalf("ListAllRateLimits() error = %v", err)
	}
	if got, want := len(limits), 200; got != want {
		t.Fatalf("rate limit count = %d, want %d", got, want)
	}
	if got, want := pages, []string{"1", "2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pages = %#v, want %#v", got, want)
	}
}

func TestListAllRateLimitsStopsWhenResultInfoMissing(t *testing.T) {
	requestCount := 0
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		if got := r.URL.Query().Get("page"); got != "1" {
			t.Fatalf("page query = %q, want 1", got)
		}
		writeTestResponse(t, w, []RateLimit{{ID: "limit-1"}}, nil)
	}))

	limits, err := api.ListAllRateLimits(context.Background(), "zone-123")
	if err != nil {
		t.Fatalf("ListAllRateLimits() error = %v", err)
	}
	if got, want := len(limits), 1; got != want {
		t.Fatalf("rate limit count = %d, want %d", got, want)
	}
	if requestCount != 1 {
		t.Fatalf("request count = %d, want 1", requestCount)
	}
}

func TestListMagicTransitResourcesUnwrapResultObjects(t *testing.T) {
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/accounts/account-123/magic/gre_tunnels":
			writeTestResponse(t, w, map[string][]MagicTransitGRETunnel{
				"gre_tunnels": {{ID: "gre-1", Name: "gre tunnel"}},
			}, nil)
		case "/accounts/account-123/magic/ipsec_tunnels":
			writeTestResponse(t, w, map[string][]MagicTransitIPsecTunnel{
				"ipsec_tunnels": {{ID: "ipsec-1", Name: "ipsec tunnel"}},
			}, nil)
		case "/accounts/account-123/magic/routes":
			writeTestResponse(t, w, map[string][]MagicTransitStaticRoute{
				"routes": {{ID: "route-1", Prefix: "192.0.2.0/24"}},
			}, nil)
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))

	greTunnels, err := api.ListMagicTransitGRETunnels(context.Background(), "account-123")
	if err != nil {
		t.Fatalf("ListMagicTransitGRETunnels() error = %v", err)
	}
	if got, want := len(greTunnels), 1; got != want || greTunnels[0].ID != "gre-1" {
		t.Fatalf("GRE tunnels = %#v, want gre-1", greTunnels)
	}

	ipsecTunnels, err := api.ListMagicTransitIPsecTunnels(context.Background(), "account-123")
	if err != nil {
		t.Fatalf("ListMagicTransitIPsecTunnels() error = %v", err)
	}
	if got, want := len(ipsecTunnels), 1; got != want || ipsecTunnels[0].ID != "ipsec-1" {
		t.Fatalf("IPsec tunnels = %#v, want ipsec-1", ipsecTunnels)
	}

	routes, err := api.ListMagicTransitStaticRoutes(context.Background(), "account-123")
	if err != nil {
		t.Fatalf("ListMagicTransitStaticRoutes() error = %v", err)
	}
	if got, want := len(routes), 1; got != want || routes[0].ID != "route-1" {
		t.Fatalf("routes = %#v, want route-1", routes)
	}
}

func TestListPagesProjectsAcceptsStringDomains(t *testing.T) {
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/accounts/account-123/pages/projects" {
			t.Fatalf("path = %q, want Pages projects path", r.URL.Path)
		}
		writeTestResponse(t, w, []map[string]interface{}{
			{
				"id":                "project-1",
				"name":              "example-pages",
				"subdomain":         "example-pages.pages.dev",
				"domains":           []string{"www.example.com"},
				"production_branch": "main",
			},
		}, map[string]int{
			"page":        1,
			"per_page":    50,
			"total_pages": 1,
		})
	}))

	projects, _, err := api.ListPagesProjects(
		context.Background(),
		AccountIdentifier("account-123"),
		ListPagesProjectsParams{PaginationOptions: PaginationOptions{Page: 1, PerPage: 50}},
	)
	if err != nil {
		t.Fatalf("ListPagesProjects() error = %v", err)
	}
	if got, want := len(projects), 1; got != want {
		t.Fatalf("project count = %d, want %d", got, want)
	}
	if got := projects[0].Domains; len(got) != 1 || got[0] != "www.example.com" {
		t.Fatalf("domains = %#v, want string domain", got)
	}
}

func TestListWorkerCronTriggersUnwrapsSchedules(t *testing.T) {
	api := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/accounts/account-123/workers/scripts/worker%20one/schedules" {
			t.Fatalf("path = %q, want worker schedules path", r.URL.EscapedPath())
		}
		writeTestResponse(t, w, map[string][]WorkerCronTrigger{
			"schedules": {
				{Cron: "*/15 * * * *"},
				{Cron: "0 0 * * *"},
			},
		}, nil)
	}))

	triggers, err := api.ListWorkerCronTriggers(
		context.Background(),
		AccountIdentifier("account-123"),
		ListWorkerCronTriggersParams{ScriptName: "worker one"},
	)
	if err != nil {
		t.Fatalf("ListWorkerCronTriggers() error = %v", err)
	}
	if got, want := triggers, []WorkerCronTrigger{{Cron: "*/15 * * * *"}, {Cron: "0 0 * * *"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("triggers = %#v, want %#v", got, want)
	}
}

func newTestAPI(t *testing.T, handler http.Handler) *API {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	api, err := NewWithAPIToken("test-token", BaseURL(server.URL), UsingRetryPolicy(0, 0, 0))
	if err != nil {
		t.Fatalf("NewWithAPIToken() error = %v", err)
	}
	return api
}

func writeTestResponse(t *testing.T, w http.ResponseWriter, result interface{}, resultInfo interface{}, errors ...ResponseInfo) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")

	payload := map[string]interface{}{
		"success": len(errors) == 0,
		"result":  result,
	}
	if resultInfo != nil {
		payload["result_info"] = resultInfo
	}
	if len(errors) > 0 {
		payload["errors"] = errors
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}

func mustAtoi(t *testing.T, value string) int {
	t.Helper()
	if value == "1" {
		return 1
	}
	if value == "2" {
		return 2
	}
	t.Fatalf("unexpected integer string %q", value)
	return 0
}
