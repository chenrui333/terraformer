// SPDX-License-Identifier: Apache-2.0

package newrelic

import (
	"net/http"
	"strings"
	"sync/atomic"
)

// lastStatus remembers the status of the latest response. After its retries, the
// SDK returns an error that no longer has it.
type lastStatus struct{ code atomic.Int64 }

func (s *lastStatus) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	s.code.Store(0)
	if err == nil {
		s.code.Store(int64(resp.StatusCode))
	}
	return resp, err
}

// Throttled reports that New Relic still limits the requests after all retries.
// GraphQL reports that with an error class and status 200. Discovery sends one
// request at a time, so a failure belongs to the latest response.
func (p *NewRelicProvider) Throttled(err error) bool {
	return p.status != nil && p.status.code.Load() == http.StatusTooManyRequests ||
		strings.Contains(err.Error(), "TOO_MANY_REQUESTS")
}
