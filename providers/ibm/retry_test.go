// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// No test of this package waits for a service to recover.
func init() { longestRetryWait = time.Millisecond }

// throttleFirst refuses the first request for each URL. An import that succeeds
// anyway proves that every client in it repeats reads.
func throttleFirst(next http.Handler) http.Handler {
	var mu sync.Mutex
	seen := make(map[string]bool)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		first := !seen[r.URL.String()] && r.Method == http.MethodGet // not the token
		seen[r.URL.String()] = true
		mu.Unlock()
		if first {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func TestVPCReadsEndAfterRetries(t *testing.T) {
	for _, tt := range []struct {
		status, page, requests int
		limited                bool
	}{
		{http.StatusTooManyRequests, 1, 1 + readRetries, true},
		{http.StatusTooManyRequests, 2, 2 + readRetries, true},
		{http.StatusServiceUnavailable, 1, 1 + readRetries, false},
		{http.StatusForbidden, 1, 1, false},
	} {
		requests := 0
		fixture := &iamFixture{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/iam/") {
				fixture.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if requests++; requests < tt.page {
				_, _ = io.WriteString(w, `{"instances":[{"id":"one"}],"next":{"href":"https://vpc.invalid/v1/instances?start=two"}}`)
				return
			}
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(tt.status)
			_, _ = io.WriteString(w, `{"errors":[{"message":"no"}]}`)
		}))
		err := importWithIAM(t, "ibm_is_instance", server.URL+"/iam", server.URL+"/v1")
		server.Close()
		if err == nil || requests != tt.requests {
			t.Errorf("status %d on page %d: %d requests, want %d: %v", tt.status, tt.page, requests, tt.requests, err)
		} else if got := new(IBMProvider).Throttled(err); got != tt.limited {
			t.Errorf("status %d on page %d: throttled = %t: %v", tt.status, tt.page, got, err)
		}
	}
}
