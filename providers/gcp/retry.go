// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/googleapis/gax-go/v2"
	"github.com/googleapis/gax-go/v2/apierror"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	"google.golang.org/api/option/internaloption"
	htransport "google.golang.org/api/transport/http"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/chenrui333/terraformer/internal/apiwait"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Most Google quotas count the requests of one minute. The waits of one
// request must outlast that, also with the shortest jitter that is likely.
const (
	maxAttempts = 8
	firstWait   = time.Second
	longestWait = 32 * time.Second
	// requestWait limits the waits for one request, commandWait those for all
	// requests of one command. An outage must not cost a minute per service.
	requestWait = 2 * time.Minute
	commandWait = 10 * time.Minute
	// callTimeout covers all attempts of one gRPC call. The defaults of some
	// clients end after 20 seconds, before a quota is available again.
	callTimeout = 5 * time.Minute
)

// RetryBudget counts how long a command waited for Google. All projects and
// regions of a command share one. The zero value is ready to use.
type RetryBudget struct {
	mu   sync.Mutex
	used time.Duration
}

func (b *RetryBudget) take(wait time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if wait > commandWait-b.used {
		return false
	}
	b.used += wait
	return true
}

type retryBudgetKey struct{}

func withRetryBudget(ctx context.Context, budget *RetryBudget) context.Context {
	return context.WithValue(ctx, retryBudgetKey{}, budget)
}

func retryBudget(ctx context.Context) *RetryBudget {
	if budget, _ := ctx.Value(retryBudgetKey{}).(*RetryBudget); budget != nil {
		return budget
	}
	return new(RetryBudget)
}

// retries counts the attempts for one request.
type retries struct {
	budget *RetryBudget
	failed int
	waited time.Duration
}

// next returns the wait before the next attempt, which is never shorter than
// what the service asked for. It is false if the request must fail now.
func (r *retries) next(ctx context.Context, asked time.Duration) (time.Duration, bool) {
	r.failed++
	if r.failed >= maxAttempts || ctx.Err() != nil {
		return 0, false
	}
	wait := min(firstWait<<(r.failed-1), longestWait)
	wait = max(asked, wait/2+rand.N(wait/2)) //nolint:gosec // jitter is no secret
	if wait > requestWait-r.waited {
		return 0, false
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= wait {
		return 0, false
	}
	if !r.budget.take(wait) {
		return 0, false
	}
	r.waited += wait
	return wait, true
}

// Default endpoints of the generated clients, which do not export them.
const (
	artifactregistryAPI     = "https://artifactregistry.googleapis.com/"
	bigqueryAPI             = "https://bigquery.googleapis.com/bigquery/v2/"
	cloudfunctionsAPI       = "https://cloudfunctions.googleapis.com/"
	dnsAPI                  = "https://dns.googleapis.com/"
	runAPI                  = "https://run.googleapis.com/"
	sqladminAPI             = "https://sqladmin.googleapis.com/"
	dataprocAPI             = "https://dataproc.googleapis.com/"
	storageAPI              = "https://storage.googleapis.com/storage/v1/"
	containerAPI            = "https://container.googleapis.com/"
	cloudresourcemanagerAPI = "https://cloudresourcemanager.googleapis.com/"
	computeAPI              = "https://compute.googleapis.com/compute/v1/"
	cloudkmsAPI             = "https://cloudkms.googleapis.com/"
	redisAPI                = "https://redis.googleapis.com/"
	pubsubAPI               = "https://pubsub.googleapis.com/"
	cloudschedulerAPI       = "https://cloudscheduler.googleapis.com/"
	secretmanagerAPI        = "https://secretmanager.googleapis.com/" //nolint:gosec // This is an address.
)

// restRetries are the options for a client of google.golang.org/api, which
// repeats no read by itself. The credentials and the endpoint are the ones that
// it would find, also with client certificates, S2A or another universe. A
// generic function around the constructors would link all their methods.
func restRetries(ctx context.Context, endpoint string) ([]option.ClientOption, error) {
	client, endpoint, err := htransport.NewClient(ctx,
		// The default scopes of all these services include this one, which covers
		// the others.
		internaloption.WithDefaultScopes("https://www.googleapis.com/auth/cloud-platform"),
		internaloption.WithDefaultEndpointTemplate(strings.Replace(endpoint, "googleapis.com", "UNIVERSE_DOMAIN", 1)),
		internaloption.WithDefaultMTLSEndpoint(strings.Replace(endpoint, "googleapis.com", "mtls.googleapis.com", 1)),
		internaloption.EnableNewAuthLibrary())
	if err != nil {
		return nil, err
	}
	client.Transport = &retryTransport{base: client.Transport, budget: retryBudget(ctx)}
	return []option.ClientOption{option.WithHTTPClient(client), option.WithEndpoint(endpoint)}, nil
}

// retryTransport repeats reads that failed for a reason that can pass.
type retryTransport struct {
	base   http.RoundTripper
	budget *RetryBudget
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !repeatable(req) {
		return t.base.RoundTrip(req)
	}
	ctx := req.Context()
	tries := retries{budget: t.budget}
	for attempt := req; ; {
		//listcheck:allow error only a failure that is tried again is dropped; the last one, or the end of the command, is returned
		resp, err := t.base.RoundTrip(attempt)
		cause, asked := transient(resp, err)
		if cause == "" {
			return resp, err
		}
		wait, ok := tries.next(ctx, asked)
		if !ok {
			return resp, err
		}
		attempt = req.Clone(ctx)
		if req.GetBody != nil {
			body, bodyErr := req.GetBody()
			if bodyErr != nil {
				return resp, err
			}
			attempt.Body = body
		}
		if resp != nil {
			// Read a short rest, so that the connection can be used again.
			_, _ = io.CopyN(io.Discard, resp.Body, 4096)
			_ = resp.Body.Close()
		}
		log.Printf("google: the service %s; trying again in %s", cause, wait.Round(100*time.Millisecond))
		if err := apiwait.Sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

// repeatable reports whether a request only reads. Google documents
// getIamPolicy as a read, although some services want it as a POST.
func repeatable(req *http.Request) bool {
	switch req.Method {
	case http.MethodGet, http.MethodHead:
		return req.Body == nil || req.GetBody != nil
	case http.MethodPost:
		return strings.HasSuffix(req.URL.Path, ":getIamPolicy") && (req.Body == nil || req.GetBody != nil)
	}
	return false
}

// transient names the cause of a failure that can pass by itself, or returns
// "". The duration is the wait that the service asked for.
func transient(resp *http.Response, err error) (string, time.Duration) {
	if err != nil {
		// Only an http.Client returns a url.Error to a transport. Here that is
		// the request for an access token, which has its own retries.
		if _, ok := errors.AsType[*url.Error](err); ok || !brokenConnection(err) {
			return "", 0
		}
		return "closed the connection or did not answer", 0
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
	case http.StatusForbidden:
		// Some APIs answer 403 for a quota as well as for a missing permission.
		//listcheck:allow error status 403 stays a failure for the caller, who also reads the rest of the body
		start, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(start), resp.Body), resp.Body}
		if readErr != nil || !throttled(googleapi.CheckResponseWithBody(resp, start)) {
			return "", 0
		}
	default:
		return "", 0
	}
	after, _ := apiwait.After(resp.Header)
	return fmt.Sprintf("answered %d", resp.StatusCode), after
}

// brokenConnection covers a connection that the other side closed, and every
// timeout. It leaves out an unknown host and a refused certificate.
func brokenConnection(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if op, ok := errors.AsType[*net.OpError](err); ok && (op.Op == "read" || op.Op == "write") {
		return true
	}
	timeout, ok := errors.AsType[net.Error](err)
	return ok && timeout.Timeout()
}

// throttled reports that a quota for requests in a period is used up, for both
// kinds of clients. Other quotas, such as a daily one, do not pass by waiting.
func throttled(err error) bool {
	if e, ok := errors.AsType[*googleapi.Error](err); ok {
		return e.Code == http.StatusTooManyRequests || e.Code == http.StatusForbidden &&
			slices.ContainsFunc(e.Errors, func(item googleapi.ErrorItem) bool {
				return item.Reason == "rateLimitExceeded" || item.Reason == "userRateLimitExceeded"
			})
	}
	return status.Code(err) == codes.ResourceExhausted
}

// unavailable reports that Google could not answer, whatever the request was.
func unavailable(err error) bool {
	if e, ok := errors.AsType[*googleapi.Error](err); ok {
		return e.Code >= http.StatusInternalServerError
	}
	return status.Code(err) == codes.Unavailable || brokenConnection(err)
}

// explainOutage says what to do about a read that failed after its retries.
func explainOutage(err error) error {
	switch {
	case err == nil:
		return nil
	case throttled(err):
		return importreport.WithReason(importreport.ReasonRateLimit, fmt.Errorf("%w: %w", importreport.Guidance(
			"Google still limits the request rate; retry the import later, or import fewer services at a time"), err))
	case unavailable(err):
		return importreport.WithReason(importreport.ReasonIncompleteDiscovery, fmt.Errorf("%w: %w", importreport.Guidance(
			"a Google API is still unavailable; retry the import later"), err))
	}
	return err
}

// grpcRetry replaces the retries of a gRPC client for one read. By default
// those clients never repeat a throttled call.
func grpcRetry(ctx context.Context) gax.CallOption {
	budget := retryBudget(ctx)
	return gax.WithRetry(func() gax.Retryer { return &grpcRetryer{ctx: ctx, retries: retries{budget: budget}} })
}

type grpcRetryer struct {
	ctx context.Context
	retries
}

func (r *grpcRetryer) Retry(err error) (time.Duration, bool) {
	switch status.Code(err) {
	case codes.ResourceExhausted, codes.Unavailable, codes.DeadlineExceeded, codes.Internal:
	default:
		return 0, false
	}
	var asked time.Duration
	if e, ok := apierror.FromError(err); ok {
		asked = e.Details().RetryInfo.GetRetryDelay().AsDuration()
	}
	wait, ok := r.next(r.ctx, asked)
	if ok {
		log.Printf("google: answered %s; trying again in %s", status.Code(err), wait.Round(100*time.Millisecond))
	}
	return wait, ok
}
