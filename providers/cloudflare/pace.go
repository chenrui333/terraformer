// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"cmp"
	"context"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenrui333/terraformer/internal/apiwait"
)

const (
	// Cloudflare allows each user this many requests in five minutes, for all
	// tokens together. One more, and it blocks the user for five minutes.
	// https://developers.cloudflare.com/fundamentals/api/reference/limits/
	requestLimit = 1200
	limitWindow  = 5 * time.Minute
	// Requests can take different times to arrive.
	windowMargin = time.Second
)

// A pacer keeps the requests of one command below Cloudflare's limit. The zero
// value is ready to use.
type pacer struct {
	mu    sync.Mutex
	limit int         // the latest one that Cloudflare named, or 0
	sent  []time.Time // times in the last window, and those promised
}

// reserve returns the time when the next request may start.
func (p *pacer) reserve() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	at := time.Now()
	past := 0
	for past < len(p.sent) && at.Sub(p.sent[past]) >= limitWindow+windowMargin {
		past++
	}
	p.sent = p.sent[past:]
	if over := len(p.sent) - cmp.Or(p.limit, requestLimit); over >= 0 {
		at = p.sent[over].Add(limitWindow + windowMargin)
	}
	p.sent = append(p.sent, at)
	return at
}

// learn reads the limit for all requests of the user, such as
// "default";q=1200;w=300. Cloudflare raises it for some users. Other names are
// for single endpoints or shorter windows.
func (p *pacer) learn(header http.Header) {
	for _, value := range header.Values("Ratelimit-Policy") {
		for policy := range strings.SplitSeq(value, ",") {
			name, fields, _ := strings.Cut(strings.TrimSpace(policy), ";")
			if name != `"default"` {
				continue
			}
			quota, window := 0, 0
			for field := range strings.SplitSeq(fields, ";") {
				key, text, _ := strings.Cut(strings.TrimSpace(field), "=")
				number, err := strconv.Atoi(text)
				switch {
				case err != nil:
				case key == "q":
					quota = number
				case key == "w":
					window = number
				}
			}
			if quota > 0 && time.Duration(window)*time.Second == limitWindow {
				p.mu.Lock()
				p.limit = quota
				p.mu.Unlock()
			}
		}
	}
}

// attemptTimeout ends a request that Cloudflare never answers. It must not
// include the waits before the request, which can take minutes.
const attemptTimeout = 2 * time.Minute

type pacedTransport struct {
	base  http.RoundTripper
	pacer *pacer
}

func (t pacedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if wait := time.Until(t.pacer.reserve()); wait > 0 {
		if wait > 10*time.Second {
			log.Printf("cloudflare: waiting %s to stay below the limit of requests in five minutes", wait.Round(time.Second))
		}
		if err := apiwait.Sleep(req.Context(), wait); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(req.Context(), attemptTimeout)
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	t.pacer.learn(resp.Header)
	resp.Body = &timedBody{resp.Body, cancel}
	return resp, nil
}

// timedBody keeps the timeout until the answer is read.
type timedBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *timedBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}
