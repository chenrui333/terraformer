// SPDX-License-Identifier: Apache-2.0

package launchdarkly

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ldapi "github.com/launchdarkly/api-client-go/v26"
)

func TestGetAccessTokensPagesAndRequestsShowAll(t *testing.T) {
	requests := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("offset") {
		case "0":
			writeTokenPage(t, w, 1, pageSize, pageSize)
		case "20":
			writeTokenPage(t, w, 21, 3, 3)
		default:
			t.Fatalf("unexpected query %q", r.URL.RawQuery)
		}
	}))
	defer server.Close()

	config := ldapi.NewConfiguration()
	config.Servers = ldapi.ServerConfigurations{{URL: server.URL}}
	client := ldapi.NewAPIClient(config)

	tokens, err := getAccessTokens(context.Background(), client, nil)
	if err != nil {
		t.Fatalf("getAccessTokens() error = %v", err)
	}
	if len(tokens) != 23 {
		t.Fatalf("getAccessTokens() returned %d tokens, want 23", len(tokens))
	}
	if len(requests) != 2 {
		t.Fatalf("requests = %v, want 2 requests", requests)
	}
	for _, query := range requests {
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatalf("failed to parse query %q: %v", query, err)
		}
		if values.Get("showAll") != "true" {
			t.Fatalf("query %q missing showAll=true", query)
		}
	}
}

func writeTokenPage(t *testing.T, w http.ResponseWriter, firstID, count, totalCount int) {
	t.Helper()

	items := make([]string, count)
	for i := range items {
		items[i] = fmt.Sprintf(
			"{\"_id\":\"token-%d\",\"ownerId\":\"owner\",\"memberId\":\"member\",\"creationDate\":1,\"lastModified\":1,\"name\":\"duplicate\",\"_links\":{}}",
			firstID+i,
		)
	}

	_, err := fmt.Fprintf(w, "{\"items\":[%s],\"totalCount\":%d}", strings.Join(items, ","), totalCount)
	if err != nil {
		t.Fatalf("failed to write token page: %v", err)
	}
}

func TestGetAccessTokensWithoutAdminRole(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("showAll") == "true" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"private"}`))
			return
		}
		writeTokenPage(t, w, 1, 2, 2)
	}))
	defer server.Close()
	config := ldapi.NewConfiguration()
	config.Servers = ldapi.ServerConfigurations{{URL: server.URL}}
	client := ldapi.NewAPIClient(config)

	for _, tc := range []struct {
		selected []string
		want     int
	}{
		{nil, 0},
		{[]string{"token-1"}, 2},
		{[]string{"token-1", "someone-elses"}, 0},
	} {
		tokens, err := getAccessTokens(context.Background(), client, tc.selected)
		if len(tokens) != tc.want || (err == nil) != (tc.want > 0) {
			t.Errorf("selected %v: %d tokens, error %v", tc.selected, len(tokens), err)
		}
		if tc.want == 0 {
			if message := importreport.ProviderFailure("discovery", err).Error(); !strings.Contains(message, "Admin token") || strings.Contains(message, "private") {
				t.Errorf("reported failure = %q", message)
			}
		}
	}
}

func TestAccessTokenResourceNameIncludesTokenID(t *testing.T) {
	got := accessTokenResourceName("duplicate", "token-123")
	want := "duplicate-token-123"
	if got != want {
		t.Fatalf("accessTokenResourceName() = %q, want %q", got, want)
	}
}
