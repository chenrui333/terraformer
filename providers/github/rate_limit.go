// SPDX-License-Identifier: Apache-2.0

package github

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/chenrui333/terraformer/internal/apiwait"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// DefaultRateLimitWait does not last until an hourly limit starts again, but
// it lasts for the limits that end after a minute or two.
const DefaultRateLimitWait = 5 * time.Minute

const (
	// maxLimitedAttempts ends a request that GitHub refuses again after each
	// wait. GitHub can ban a client that goes on forever.
	maxLimitedAttempts = 5
	// GitHub counts REST and GraphQL separately, but a secondary limit is for
	// all requests.
	limitREST    = "core"
	limitGraphQL = "graphql"
	limitAll     = ""
)

// RateLimitWait is the time that one command may wait for GitHub: for its rate
// limits, and when it is not available.
// All its requests share it. A wait of several requests at once counts once.
type RateLimitWait struct {
	total time.Duration

	mu    sync.Mutex
	used  time.Duration
	paid  time.Time           // the budget covers the time until here
	until map[string]limitEnd // no request before, by kind of limit
}

// limitEnd has the same moment by two clocks, which can differ.
type limitEnd struct {
	local  time.Time // for the wait
	server time.Time // for messages
}

func NewRateLimitWait(total time.Duration) *RateLimitWait {
	return &RateLimitWait{total: total, until: make(map[string]limitEnd)}
}

func (w *RateLimitWait) left() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.total - w.used
}

func (w *RateLimitWait) block(kind string, wait time.Duration, server time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if until := time.Now().Add(wait); until.After(w.until[kind].local) {
		w.until[kind] = limitEnd{until, server}
	}
}

// end needs the lock.
func (w *RateLimitWait) end(kind string) limitEnd {
	until := w.until[kind]
	if all := w.until[limitAll]; all.local.After(until.local) {
		return all
	}
	return until
}

// wait returns when a request of this kind is allowed, or fails at once if the
// budget or the context ends before.
func (w *RateLimitWait) wait(ctx context.Context, kind string) (waited bool, err error) {
	for {
		w.mu.Lock()
		now, until := time.Now(), w.end(kind).local
		if !until.After(now) {
			w.mu.Unlock()
			return waited, nil
		}
		allowed := w.charge(ctx, now, until, "the rate limit is reached")
		w.mu.Unlock()
		if !allowed {
			return waited, w.refuse(kind)
		}
		if err := apiwait.Sleep(ctx, until.Sub(now)); err != nil {
			return waited, err
		}
		waited = true // Another request can have met a new limit since.
	}
}

// charge takes a wait from the budget, unless it does not fit or the context
// ends before. It needs the lock.
func (w *RateLimitWait) charge(ctx context.Context, now, until time.Time, reason string) bool {
	if w.paid.Before(now) {
		w.paid = now
	}
	cost := max(0, until.Sub(w.paid))
	if deadline, limited := ctx.Deadline(); cost > w.total-w.used || limited && deadline.Before(until) {
		return false
	}
	if cost > 0 {
		w.used += cost
		w.paid = until
		log.Printf("github: %s; waiting for %s", reason, until.Sub(now).Round(time.Second))
	}
	return true
}

// pause waits before one request is sent again. It is false if the budget or the
// context ends before.
func (w *RateLimitWait) pause(ctx context.Context, wait time.Duration) (bool, error) {
	now := time.Now()
	w.mu.Lock()
	allowed := w.charge(ctx, now, now.Add(wait), "the server is not available")
	w.mu.Unlock()
	if !allowed {
		return false, nil
	}
	return true, apiwait.Sleep(ctx, wait)
}

func (w *RateLimitWait) refuse(kind string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return &importreport.StopError{Reason: importreport.ReasonRateLimit, Text: importreport.Guidance(fmt.Sprintf(
		"GitHub limits the request rate until %s, and %s of the %s from --rate-limit-wait are left; rerun the import after that time, or allow a longer wait",
		w.end(kind).server.UTC().Format(time.RFC3339), (w.total - w.used).Round(time.Second), w.total))}
}

// rateLimitTransport waits when GitHub limits the request rate or is not
// available, and then sends a read again. go-github could wait for some limits, but without a budget. It
// must not check them itself: it would refuse requests before they get here.
type rateLimitTransport struct {
	base   http.RoundTripper
	graph  string // path of the GraphQL endpoint
	tokens oauth2.TokenSource
	waits  *RateLimitWait
}

func (t *rateLimitTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Terraformer sends only queries to GraphQL. A repository can have that name.
	graphQL := req.Method == http.MethodPost && req.URL.Path == t.graph && req.GetBody != nil
	if req.Method != http.MethodGet && req.Method != http.MethodHead && !graphQL {
		return t.base.RoundTrip(req)
	}
	kind := limitREST
	if graphQL {
		kind = limitGraphQL
	}
	attempt := req
	for tries := 1; ; tries++ {
		waited, err := t.waits.wait(req.Context(), kind)
		if err != nil {
			return nil, err
		}
		if waited {
			if attempt, err = t.renew(req); err != nil {
				return nil, err
			}
		}
		resp, err := t.base.RoundTrip(attempt)
		if err != nil {
			return resp, err
		}
		exceeded, err := limitExceeded(resp, graphQL)
		if err != nil {
			_ = resp.Body.Close()
			return nil, err
		}
		now := apiwait.Now(resp.Header)
		reset, spent := resetTime(resp.Header)
		if spent {
			// The next request would fail, also if this one was the last to succeed.
			name := cmp.Or(resp.Header.Get("X-RateLimit-Resource"), kind)
			// Both times have full seconds only.
			t.waits.block(name, max(0, reset.Sub(now))+time.Second, reset)
			if exceeded {
				kind = name
			}
		}
		if !exceeded {
			if !unavailable(resp.StatusCode) || tries == maxLimitedAttempts {
				return resp, nil
			}
			after, _ := apiwait.After(resp.Header)
			again, err := t.waits.pause(req.Context(), max(after, time.Second<<(tries-1)))
			if err == nil && !again {
				return resp, nil // The caller reports the failure.
			}
			_ = resp.Body.Close()
			if err == nil {
				attempt, err = t.renew(req)
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		_ = resp.Body.Close()
		if after, ok := apiwait.After(resp.Header); ok {
			after = max(after, time.Second)
			t.waits.block(limitAll, after, now.Add(after))
		} else if !spent {
			// GitHub asks for at least a minute, and more after each failure.
			wait := time.Minute << (tries - 1)
			t.waits.block(limitAll, wait, now.Add(wait))
		}
		if tries == maxLimitedAttempts {
			return nil, t.waits.refuse(kind)
		}
	}
}

// A 500 can be the answer to the request itself.
func unavailable(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// renew copies the request after a wait. A long one can outlast the token of a
// GitHub App.
func (t *rateLimitTransport) renew(req *http.Request) (*http.Request, error) {
	attempt := req.Clone(req.Context())
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		attempt.Body = body
	}
	// go-github sets no token for another host.
	if t.tokens != nil && req.Header.Get("Authorization") != "" {
		token, err := t.tokens.Token()
		if err != nil {
			return nil, err
		}
		token.SetAuthHeader(attempt)
	}
	return attempt, nil
}

// resetTime reports that no request is left, and when the next hour starts by
// the clock of the server.
func resetTime(header http.Header) (time.Time, bool) {
	if header.Get("X-RateLimit-Remaining") != "0" {
		return time.Time{}, false
	}
	reset, err := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64)
	return time.Unix(reset, 0), err == nil && reset > 0
}

// limitExceeded tells a rate limit from a missing permission, which can have
// the same status. GraphQL reports a limit with status 200.
func limitExceeded(resp *http.Response, graphQL bool) (bool, error) {
	var size int64 = 1 << 20
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return true, nil
	case resp.StatusCode == http.StatusForbidden:
		if resp.Header.Get("Retry-After") != "" {
			return true, nil
		}
	case resp.StatusCode == http.StatusOK && graphQL:
		size = 1 << 30
	default:
		return false, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, size))
	if err != nil {
		return false, err
	}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(body), resp.Body), resp.Body}

	var answer struct {
		Message          string `json:"message"`
		DocumentationURL string `json:"documentation_url"`
		Errors           []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &answer) != nil && resp.StatusCode == http.StatusOK {
		return false, nil // The caller reports what is wrong with it.
	}
	for _, e := range answer.Errors {
		if graphQL && (strings.HasPrefix(e.Type, "RATE_LIMIT") || namesLimit(e.Message)) {
			return true, nil
		}
	}
	if resp.StatusCode == http.StatusOK {
		return false, nil
	}
	return namesLimit(answer.Message) || strings.HasSuffix(answer.DocumentationURL, "rate-limits") ||
		answer.Message == "" && resp.Header.Get("X-RateLimit-Remaining") == "0", nil
}

func namesLimit(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "rate limit") || strings.Contains(message, "abuse detection")
}
