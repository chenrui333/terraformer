// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	cloudbuild "cloud.google.com/go/cloudbuild/apiv1/v2"
	"cloud.google.com/go/cloudbuild/apiv1/v2/cloudbuildpb"
	"google.golang.org/api/cloudresourcemanager/v1"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// retryingClient reaches only the given handler, over a network in memory.
func retryingClient(t *testing.T, budget *RetryBudget, handler http.HandlerFunc) []option.ClientOption {
	t.Helper()
	server := httptest.NewTestServer(t, handler)
	client := &http.Client{Transport: &retryTransport{base: server.Client().Transport, budget: budget}}
	return []option.ClientOption{option.WithHTTPClient(client), option.WithEndpoint(server.URL + "/")}
}

func networkLister(t *testing.T, budget *RetryBudget, handler http.HandlerFunc) *GCPFacade {
	t.Helper()
	original := newComputeService
	t.Cleanup(func() { newComputeService = original })
	options := retryingClient(t, budget, handler)
	newComputeService = func(ctx context.Context) (*compute.Service, error) { return compute.NewService(ctx, options...) }
	service := &NetworksGenerator{}
	service.SetArgs(map[string]any{"project": "demo", "region": compute.Region{}})
	return &GCPFacade{service: service, retries: budget}
}

func answer(status int, body string, headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i+1 < len(headers); i += 2 {
			w.Header().Set(headers[i], headers[i+1])
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func reason(name string) string {
	return fmt.Sprintf(`{"error":{"code":403,"message":"no","errors":[{"reason":%q,"message":"no"}]}}`, name)
}

func TestTransientFailuresAreRepeated(t *testing.T) {
	for name, tt := range map[string]struct {
		fail http.HandlerFunc
		wait time.Duration // that the service asks for
	}{
		"429":                       {fail: answer(429, "slow down")},
		"500":                       {fail: answer(500, "")},
		"502":                       {fail: answer(502, "")},
		"503":                       {fail: answer(503, "")},
		"504":                       {fail: answer(504, "")},
		"403 rateLimitExceeded":     {fail: answer(403, reason("rateLimitExceeded"))},
		"403 userRateLimitExceeded": {fail: answer(403, reason("userRateLimitExceeded"))},
		"closed connection":         {fail: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }},
		"Retry-After in seconds":    {fail: answer(429, "", "Retry-After", "40"), wait: 40 * time.Second},
		"Retry-After as a date": {fail: func(w http.ResponseWriter, r *http.Request) {
			now := time.Now().UTC().Add(time.Hour) // The clock of the server is ahead.
			answer(503, "", "Date", now.Format(http.TimeFormat), "Retry-After", now.Add(50*time.Second).Format(http.TimeFormat))(w, r)
		}, wait: 50 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				g := networkLister(t, new(RetryBudget), func(w http.ResponseWriter, r *http.Request) {
					if requests++; requests == 1 {
						tt.fail(w, r)
						return
					}
					answer(200, `{"items":[{"name":"one"}]}`)(w, r)
				})
				start := time.Now()
				if err := g.InitResources(); err != nil {
					t.Fatal(err)
				}
				if requests != 2 || len(g.GetResources()) != 1 {
					t.Errorf("%d requests found %d networks", requests, len(g.GetResources()))
				}
				if waited := time.Since(start); waited < max(tt.wait, firstWait/2) || waited > max(tt.wait, firstWait) {
					t.Errorf("waited %s, want %s", waited, tt.wait)
				}
			})
		})
	}
}

func TestPermanentFailuresAreNotRepeated(t *testing.T) {
	for name, fail := range map[string]http.HandlerFunc{
		"400":                    answer(400, "bad"),
		"401":                    answer(401, "sign in", "Retry-After", "1"),
		"403":                    answer(403, reason("forbidden")),
		"403 without a reason":   answer(403, "Forbidden"),
		"403 dailyLimitExceeded": answer(403, reason("dailyLimitExceeded")),
		"403 quotaExceeded":      answer(403, reason("quotaExceeded")),
		"404":                    answer(404, "none"),
		"501":                    answer(501, ""),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				g := networkLister(t, new(RetryBudget), func(w http.ResponseWriter, r *http.Request) {
					requests++
					fail(w, r)
				})
				start := time.Now()
				err := g.InitResources()
				apiErr, ok := errors.AsType[*googleapi.Error](err)
				if !ok || fmt.Sprint(apiErr.Code) != name[:3] {
					t.Fatalf("got %v", err)
				}
				if strings.Contains(name, "Exceeded") && len(apiErr.Errors) != 1 {
					t.Error("reading the reason lost the response")
				}
				if requests != 1 || time.Since(start) != 0 {
					t.Errorf("%d requests in %s, want one", requests, time.Since(start))
				}
			})
		})
	}
}

func TestPaginationContinuesAfterRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tokens []string
		g := networkLister(t, new(RetryBudget), func(w http.ResponseWriter, r *http.Request) {
			token := r.URL.Query().Get("pageToken")
			tokens = append(tokens, token)
			switch len(tokens) {
			case 1:
				answer(200, `{"items":[{"name":"one"}],"nextPageToken":"b"}`)(w, r)
			case 2:
				answer(429, "", "Retry-After", "5")(w, r)
			case 3, 5:
				answer(503, "")(w, r)
			case 4:
				answer(200, `{"items":[{"name":"two"}],"nextPageToken":"c"}`)(w, r)
			default:
				answer(200, `{"items":[{"name":"three"}]}`)(w, r)
			}
		})
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, r := range g.GetResources() {
			names = append(names, r.InstanceState.ID)
		}
		if !slices.Equal(names, []string{"one", "two", "three"}) || !slices.Equal(tokens, []string{"", "b", "b", "b", "c", "c"}) {
			t.Errorf("found %v with the pages %q", names, tokens)
		}
	})
}

func TestExhaustedRetriesFailDiscovery(t *testing.T) {
	for code, want := range map[int]importreport.Reason{
		429: importreport.ReasonRateLimit,
		503: importreport.ReasonIncompleteDiscovery,
	} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				g := networkLister(t, new(RetryBudget), func(w http.ResponseWriter, r *http.Request) {
					if requests++; requests == 1 {
						answer(200, `{"items":[{"name":"one"}],"nextPageToken":"b"}`)(w, r)
						return
					}
					answer(code, "secret response")(w, r)
				})
				start := time.Now()
				err := g.InitResources()
				if got := importreport.ReasonFor(err, ""); got != want {
					t.Errorf("reason %q of %v, want %q", got, err, want)
				}
				if text := importreport.ProviderFailure("resource discovery", err).Error(); !strings.Contains(text, "still ") || strings.Contains(text, "secret") {
					t.Errorf("message: %s", text)
				}
				if len(g.GetResources()) != 0 {
					t.Error("kept the first page of an incomplete list")
				}
				if waited := time.Since(start); requests != 1+maxAttempts || waited < time.Minute/2 || waited > requestWait {
					t.Errorf("%d requests in %s", requests, waited)
				}
			})
		})
	}
}

// The advice to check the name and the permission would mislead here.
func TestThrottledRegionLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		networkLister(t, new(RetryBudget), answer(429, "", "Retry-After", "3600"))
		var p GCPProvider
		err := p.Init([]string{"us-west1", "demo"})
		if importreport.ReasonFor(err, "") != importreport.ReasonRateLimit || !strings.Contains(err.Error(), "still limits the request rate") {
			t.Error(err)
		}
	})
}

func TestLongRetryAfterFailsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests := 0
		g := networkLister(t, new(RetryBudget), func(w http.ResponseWriter, r *http.Request) {
			requests++
			answer(429, "", "Retry-After", "3600")(w, r)
		})
		start := time.Now()
		if err := g.InitResources(); importreport.ReasonFor(err, "") != importreport.ReasonRateLimit || requests != 1 || time.Since(start) != 0 {
			t.Errorf("%d requests in %s: %v", requests, time.Since(start), err)
		}
	})
}

// During an outage every service fails. Together they must not wait longer
// than one command may.
func TestWorkersShareTheRetryBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget := new(RetryBudget)
		options := retryingClient(t, budget, answer(503, ""))
		client, err := compute.NewService(t.Context(), options...)
		if err != nil {
			t.Fatal(err)
		}
		var workers sync.WaitGroup
		for range 4 {
			workers.Go(func() {
				for range 20 {
					if _, err := client.Networks.List("demo").Context(t.Context()).Do(); err == nil {
						t.Error("the outage was not reported")
					}
				}
			})
		}
		start := time.Now()
		workers.Wait()
		if budget.used > commandWait || budget.used < commandWait-longestWait || time.Since(start) > commandWait {
			t.Errorf("waited %s in total, for %s", budget.used, time.Since(start))
		}
	})
}

func TestWaitEndsWithTheCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests := 0
		g := networkLister(t, new(RetryBudget), func(w http.ResponseWriter, r *http.Request) {
			requests++
			answer(429, "", "Retry-After", "60")(w, r)
		})
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(3*time.Second, cancel)
		g.UseContext(ctx)
		start := time.Now()
		if err := g.InitResources(); !errors.Is(err, context.Canceled) || time.Since(start) != 3*time.Second || requests != 1 {
			t.Errorf("%d requests in %s: %v", requests, time.Since(start), err)
		}
		// A deadline before the end of the wait makes waiting pointless.
		ctx, cancel = context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		g.UseContext(ctx)
		start = time.Now()
		if err := g.InitResources(); importreport.ReasonFor(err, "") != importreport.ReasonRateLimit || time.Since(start) != 0 || requests != 2 {
			t.Errorf("%d requests in %s: %v", requests, time.Since(start), err)
		}
	})
}

func TestOnlyReadsAreRepeated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var requests []string
		client, err := cloudresourcemanager.NewService(t.Context(), retryingClient(t, new(RetryBudget), func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			requests = append(requests, r.URL.Path+" "+strings.TrimSpace(string(body)))
			if len(requests) == 2 {
				answer(200, `{"etag":"one"}`)(w, r)
				return
			}
			answer(503, "")(w, r)
		})...)
		if err != nil {
			t.Fatal(err)
		}
		policy, err := client.Projects.GetIamPolicy("demo", &cloudresourcemanager.GetIamPolicyRequest{
			Options: &cloudresourcemanager.GetPolicyOptions{RequestedPolicyVersion: 3},
		}).Context(t.Context()).Do()
		if err != nil || policy.Etag != "one" || len(requests) != 2 || requests[0] != requests[1] || !strings.Contains(requests[0], `"requestedPolicyVersion":3`) {
			t.Errorf("read after %q: %v", requests, err)
		}
		requests = requests[:0]
		_, err = client.Projects.SetIamPolicy("demo", &cloudresourcemanager.SetIamPolicyRequest{}).Context(t.Context()).Do()
		if err == nil || len(requests) != 1 {
			t.Errorf("a write was sent %d times: %v", len(requests), err)
		}
	})
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestConnectionErrors(t *testing.T) {
	reset := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	for name, tt := range map[string]struct {
		err    error
		repeat bool
	}{
		"reset":         {reset, true},
		"dial timeout":  {&net.OpError{Op: "dial", Err: &net.DNSError{IsTimeout: true}}, true},
		"unknown host":  {&net.OpError{Op: "dial", Err: &net.DNSError{IsNotFound: true}}, false},
		"refused":       {&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, false},
		"certificate":   {&net.OpError{Op: "remote error", Err: errors.New("tls: bad certificate")}, false},
		"token request": {&url.Error{Op: "Post", URL: "https://token.invalid", Err: reset}, false}, // It has its own retries.
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				transport := &retryTransport{budget: new(RetryBudget), base: roundTrip(func(*http.Request) (*http.Response, error) {
					attempts++
					return nil, tt.err
				})}
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://compute.invalid/", nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := transport.RoundTrip(req); !errors.Is(err, tt.err) { //nolint:bodyclose // there is no response
					t.Error(err)
				}
				want := 1
				if tt.repeat {
					want = maxAttempts
				}
				if attempts != want {
					t.Errorf("%d attempts, want %d", attempts, want)
				}
			})
		})
	}
}

type failingTriggers struct {
	cloudbuildpb.UnimplementedCloudBuildServer
	calls int
	fail  func(call int) error
}

func (s *failingTriggers) ListBuildTriggers(_ context.Context, req *cloudbuildpb.ListBuildTriggersRequest) (*cloudbuildpb.ListBuildTriggersResponse, error) {
	s.calls++
	if err := s.fail(s.calls); err != nil {
		return nil, err
	}
	if req.PageToken == "" {
		return &cloudbuildpb.ListBuildTriggersResponse{NextPageToken: "next", Triggers: []*cloudbuildpb.BuildTrigger{{Id: "one", Name: "one"}}}, nil
	}
	return &cloudbuildpb.ListBuildTriggersResponse{Triggers: []*cloudbuildpb.BuildTrigger{{Id: "two", Name: "two"}}}, nil
}

func (s *failingTriggers) client(t *testing.T) *cloudbuild.Client {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	cloudbuildpb.RegisterCloudBuildServer(server, s)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///cloudbuild", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client, err := cloudbuild.NewClient(t.Context(), option.WithGRPCConn(conn))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestGRPCRetries(t *testing.T) {
	throttle, err := status.New(codes.ResourceExhausted, "quota").WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(40 * time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		fail   func(call int) error
		calls  int
		min    time.Duration
		reason importreport.Reason
	}{
		"throttled second page": {calls: 3, min: 40 * time.Second, fail: func(call int) error {
			if call == 2 {
				return throttle.Err()
			}
			return nil
		}},
		"always throttled": {calls: maxAttempts, min: time.Minute / 2, reason: importreport.ReasonRateLimit, fail: func(int) error {
			return status.Error(codes.ResourceExhausted, "quota")
		}},
		// More calls would show retries inside of retries.
		"always unavailable": {calls: maxAttempts, min: time.Minute / 2, reason: importreport.ReasonIncompleteDiscovery, fail: func(int) error {
			return status.Error(codes.Unavailable, "outage")
		}},
		"denied": {calls: 1, reason: importreport.ReasonPermission, fail: func(int) error {
			return status.Error(codes.PermissionDenied, "denied")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				triggers := &failingTriggers{fail: tt.fail}
				client := triggers.client(t)
				var g CloudBuildGenerator
				g.SetArgs(map[string]any{"region": compute.Region{}})
				start := time.Now()
				err = explainOutage(g.loadTriggers(t.Context(), client, "demo"))
				if got := importreport.ReasonFor(err, ""); got != tt.reason || (err == nil) != (tt.reason == "") {
					t.Errorf("reason %q of %v, want %q", got, err, tt.reason)
				}
				if tt.reason == "" && len(g.Resources) != 2 {
					t.Errorf("found %d triggers, want 2", len(g.Resources))
				}
				if waited := time.Since(start); triggers.calls != tt.calls || waited < tt.min || waited > requestWait {
					t.Errorf("%d calls in %s, want %d", triggers.calls, waited, tt.calls)
				}
			})
		})
	}
}

// The triggers of the region are complete. Only the check for global triggers
// that the import leaves out is throttled.
func TestThrottledCheckForGlobalTriggers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		triggers := &failingTriggers{fail: func(call int) error {
			if call > 2 {
				return status.Error(codes.ResourceExhausted, "quota")
			}
			return nil
		}}
		var skips importreport.Skips
		g := &CloudBuildGenerator{}
		globalArgs(g, "us-central1")
		g.GetArgs()["regions"] = []string{"us-central1"}
		g.CollectSkips(&skips)
		if err := g.loadTriggers(t.Context(), triggers.client(t), "demo"); err != nil || len(g.Resources) != 2 {
			t.Fatalf("found %d triggers: %v", len(g.Resources), err)
		}
		want := []importreport.Skip{{Reason: importreport.ReasonRateLimit, Type: "google_cloudbuild_trigger", Lists: 1}}
		if got := skips.All(); !slices.Equal(got, want) {
			t.Errorf("reported %+v, want %+v", got, want)
		}
	})
}

func TestInterruptedCheckForGlobalTriggers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		triggers := &failingTriggers{fail: func(call int) error {
			if call > 2 {
				time.AfterFunc(100*time.Millisecond, cancel)
				return status.Error(codes.ResourceExhausted, "quota")
			}
			return nil
		}}
		var skips importreport.Skips
		g := &CloudBuildGenerator{}
		globalArgs(g, "us-central1")
		g.GetArgs()["regions"] = []string{"us-central1"}
		g.CollectSkips(&skips)
		if err := g.loadTriggers(ctx, triggers.client(t), "demo"); !errors.Is(err, context.Canceled) || len(skips.All()) != 0 {
			t.Errorf("got %v and %+v", err, skips.All())
		}
	})
}

// The body of a 403 can end early. The answer must stay a failure.
func TestUnreadableRefusal(t *testing.T) {
	requests := 0
	transport := &retryTransport{budget: new(RetryBudget), base: roundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		body := io.MultiReader(strings.NewReader(`{"error":`), iotest.ErrReader(syscall.ECONNRESET))
		return &http.Response{Request: r, StatusCode: http.StatusForbidden, Header: http.Header{}, Body: io.NopCloser(body)}, nil
	})}
	service, err := compute.NewService(t.Context(), option.WithHTTPClient(&http.Client{Transport: transport}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Networks.List("demo").Do()
	if failure, ok := errors.AsType[*googleapi.Error](err); !ok || failure.Code != http.StatusForbidden || requests != 1 {
		t.Errorf("%d requests, got %v", requests, err)
	}
	resp, err := transport.RoundTrip(httptest.NewRequest(http.MethodGet, "https://compute.invalid/", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if start, err := io.ReadAll(resp.Body); string(start) != `{"error":` || !errors.Is(err, syscall.ECONNRESET) {
		t.Errorf("read %q, %v", start, err)
	}
}
