// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"time"
)

// requestTimeout bounds one attempt. The client bounds only its retries.
const requestTimeout = 2 * time.Minute

const rateLimitReset = "X-RateLimit-Reset"

// retryAfterTransport names the time to wait in the only header that the
// client reads. A proxy in front of Datadog can answer with the other one.
type retryAfterTransport struct{}

func (retryAfterTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get(rateLimitReset) != "" {
		return resp, err
	}
	after := resp.Header.Get("Retry-After")
	if date, err := http.ParseTime(after); err == nil {
		after = strconv.Itoa(int(math.Ceil(max(0, time.Until(date).Seconds()))))
	}
	if after != "" {
		resp.Header.Set(rateLimitReset, after)
	}
	return resp, nil
}

// authContext has the credentials of one context, and ends with the other.
type authContext struct {
	context.Context
	credentials context.Context
}

func (c authContext) Value(key any) any {
	if value := c.credentials.Value(key); value != nil {
		return value
	}
	return c.Context.Value(key)
}

// UseContext ends requests, and waits between them, with the command.
func (s *DatadogService) UseContext(ctx context.Context) {
	if credentials, ok := s.Args["auth"].(context.Context); ok {
		s.Args["auth"] = authContext{ctx, credentials}
	}
}
