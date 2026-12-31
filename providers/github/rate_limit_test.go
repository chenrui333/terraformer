// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	githubAPI "github.com/google/go-github/v94/github"
	"golang.org/x/oauth2"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// limitedClient reaches only the given handler, over a network in memory.
func limitedClient(t *testing.T, waits *RateLimitWait, tokens oauth2.TokenSource, handler http.HandlerFunc) *githubAPI.Client {
	t.Helper()
	server := httptest.NewTestServer(t, handler)
	network := server.Client().Transport // starts the server
	baseURL := server.URL + "/"
	options := []githubAPI.ClientOptionsFunc{
		githubAPI.WithURLs(&baseURL, &baseURL), githubAPI.WithDisableRateLimitCheck(),
		githubAPI.WithTransport(&rateLimitTransport{base: network, graph: "/graphql", tokens: tokens, waits: waits}),
	}
	if tokens != nil {
		options = append(options, githubAPI.WithTokenSource(tokens))
	}
	client, err := githubAPI.NewClient(options...)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func answer(w http.ResponseWriter, status int, body string, headers ...string) {
	for i := 0; i+1 < len(headers); i += 2 {
		w.Header().Set(headers[i], headers[i+1])
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func resetIn(wait time.Duration) string {
	return strconv.FormatInt(time.Now().Add(wait).Unix(), 10)
}

const (
	primaryLimit   = `{"message":"API rate limit exceeded for user ID 1."}`
	secondaryLimit = `{"message":"You have exceeded a secondary rate limit. Please wait."}`
)

func TestRateLimitsAreWaitedFor(t *testing.T) {
	for name, tt := range map[string]struct {
		limit func(http.ResponseWriter)
		want  time.Duration
	}{
		"primary limit": {func(w http.ResponseWriter) {
			answer(w, 403, primaryLimit, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(90*time.Second))
		}, 91 * time.Second},
		"primary limit with status 429": {func(w http.ResponseWriter) {
			answer(w, 429, primaryLimit, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(90*time.Second))
		}, 91 * time.Second},
		"primary limit of a server with another clock": {func(w http.ResponseWriter) {
			answer(w, 403, primaryLimit, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(time.Hour+20*time.Second),
				"Date", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
		}, 21 * time.Second},
		"primary limit that has just ended": {func(w http.ResponseWriter) {
			answer(w, 403, primaryLimit, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(-time.Second))
		}, time.Second},
		"Retry-After in seconds": {func(w http.ResponseWriter) { answer(w, 403, secondaryLimit, "Retry-After", "30") }, 30 * time.Second},
		"Retry-After as a date": {func(w http.ResponseWriter) {
			answer(w, 429, "", "Retry-After", time.Now().Add(45*time.Second).UTC().Format(http.TimeFormat))
		}, 45 * time.Second},
		"both limits": {func(w http.ResponseWriter) {
			answer(w, 403, secondaryLimit, "Retry-After", "30", "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(2*time.Minute))
		}, 121 * time.Second},
		"secondary limit without a time": {func(w http.ResponseWriter) { answer(w, 403, secondaryLimit) }, time.Minute},
		"secondary limit by its documentation": {func(w http.ResponseWriter) {
			answer(w, 403, `{"message":"Wait","documentation_url":"https://docs.github.com/rest/using-the-rest-api/rate-limits-for-the-rest-api#about-secondary-rate-limits"}`)
		}, time.Minute},
		"429 without a time": {func(w http.ResponseWriter) { answer(w, 429, "") }, time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var pages []string
				client := limitedClient(t, NewRateLimitWait(DefaultRateLimitWait), nil, func(w http.ResponseWriter, r *http.Request) {
					page := r.URL.Query().Get("page")
					pages = append(pages, page)
					switch {
					case len(pages) == 2:
						tt.limit(w)
					case page == "":
						writeGitHubTestPage(w, r, "http://"+r.Host, 2, `[{"login":"one"}]`)
					default:
						writeGitHubTestPage(w, r, "", 0, `[{"login":"two"}]`)
					}
				})
				start := time.Now()
				members, err := createMembershipsResources(t.Context(), client, "demo")
				if err != nil {
					t.Fatal(err)
				}
				if waited := time.Since(start); waited != tt.want {
					t.Errorf("waited %s, want %s", waited, tt.want)
				}
				if len(members) != 2 || !slices.Equal(pages, []string{"", "2", "2"}) {
					t.Errorf("found %d members with the pages %q", len(members), pages)
				}
			})
		})
	}
}

func TestGraphQLLimitsHaveStatus200(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var bodies []string
		client := limitedClient(t, NewRateLimitWait(DefaultRateLimitWait), nil, func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			bodies = append(bodies, string(body))
			switch len(bodies) {
			case 1:
				answer(w, 200, `{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`,
					"X-RateLimit-Resource", "graphql", "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(10*time.Second))
			case 2:
				answer(w, 200, `{"errors":[{"message":"You have exceeded a secondary rate limit"}]}`, "Retry-After", "20")
			case 3:
				answer(w, 200, `{"data":{"text":"RATE_LIMITED"}}`)
			default:
				answer(w, 200, `{"errors":[{"type":"FORBIDDEN","message":"no access"}]}`)
			}
		})
		start := time.Now()
		var page struct {
			Errors []struct{ Type string }
			Data   struct{ Text string }
		}
		if err := queryGraphQL(t.Context(), client, "query", map[string]any{"cursor": "next"}, &page); err != nil {
			t.Fatal(err)
		}
		if page.Data.Text != "RATE_LIMITED" || time.Since(start) != 31*time.Second || len(bodies) != 3 || bodies[0] != bodies[2] || !strings.Contains(bodies[2], "next") {
			t.Errorf("read %+v with %q after %s", page, bodies, time.Since(start))
		}
		if err := queryGraphQL(t.Context(), client, "query", nil, &page); err != nil || len(page.Errors) != 1 || len(bodies) != 4 {
			t.Errorf("a denied query was not passed on: %+v, %v", page, err)
		}
	})
}

func TestOtherFailuresAreNotRepeated(t *testing.T) {
	for name, tt := range map[string]struct {
		fail    func(http.ResponseWriter)
		message string
	}{
		"no permission": {func(w http.ResponseWriter) {
			answer(w, 403, `{"message":"Must have admin rights"}`, "X-RateLimit-Remaining", "4000")
		}, "Must have admin rights"},
		"no permission with the last request": {func(w http.ResponseWriter) {
			answer(w, 403, `{"message":"Must have admin rights"}`, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(time.Hour))
		}, "Must have admin rights"},
		"signed out": {func(w http.ResponseWriter) { answer(w, 401, `{"message":"Bad credentials"}`) }, "Bad credentials"},
		"absent":     {func(w http.ResponseWriter) { answer(w, 404, `{"message":"Not Found"}`) }, "Not Found"},
		"invalid":    {func(w http.ResponseWriter) { answer(w, 422, `{"message":"Validation Failed"}`) }, "Validation Failed"},
		"broken":     {func(w http.ResponseWriter) { answer(w, 500, `{"message":"Server Error"}`) }, "Server Error"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				client := limitedClient(t, NewRateLimitWait(DefaultRateLimitWait), nil, func(w http.ResponseWriter, _ *http.Request) {
					requests++
					tt.fail(w)
				})
				start := time.Now()
				_, err := createMembershipsResources(t.Context(), client, "demo")
				if err == nil || !strings.Contains(err.Error(), tt.message) {
					t.Errorf("lost the answer: %v", err)
				}
				if requests != 1 || time.Since(start) != 0 {
					t.Errorf("%d requests in %s, want one", requests, time.Since(start))
				}
			})
		})
	}
}

func TestOutages(t *testing.T) {
	for name, tt := range map[string]struct {
		budget   time.Duration
		failures int
		headers  []string
		requests int
		waited   time.Duration
	}{
		"recovers":              {DefaultRateLimitWait, 2, nil, 3, 3 * time.Second},
		"Retry-After":           {DefaultRateLimitWait, 1, []string{"Retry-After", "40"}, 2, 40 * time.Second},
		"does not end":          {DefaultRateLimitWait, 100, nil, maxLimitedAttempts, 15 * time.Second},
		"longer than allowed":   {DefaultRateLimitWait, 100, []string{"Retry-After", "600"}, 1, 0},
		"more than the budget":  {4 * time.Second, 100, nil, 3, 3 * time.Second},
		"no wait by the user":   {0, 100, nil, 1, 0},
		"later than any budget": {DefaultRateLimitWait, 100, []string{"Retry-After", "9223372036854775807"}, 1, 0},
	} {
		for _, status := range []int{502, 503, 504} {
			for _, graphQL := range []bool{false, true} {
				t.Run(fmt.Sprint(name, " ", status, " graphql=", graphQL), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						requests := 0
						waits := NewRateLimitWait(tt.budget)
						client := limitedClient(t, waits, nil, func(w http.ResponseWriter, r *http.Request) {
							body, err := io.ReadAll(r.Body)
							if err != nil || graphQL && !strings.Contains(string(body), "viewer") {
								t.Errorf("lost the query: %q, %v", body, err)
							}
							switch requests++; {
							case requests <= tt.failures:
								answer(w, status, `{"message":"no server"}`, tt.headers...)
							case graphQL:
								answer(w, 200, `{"data":{}}`)
							default:
								answer(w, 200, `[]`)
							}
						})
						start := time.Now()
						var err error
						if graphQL {
							var page struct{}
							err = queryGraphQL(t.Context(), client, "query{viewer{login}}", nil, &page)
						} else {
							_, err = createMembershipsResources(t.Context(), client, "demo")
						}
						if recovers := tt.failures < 100; (err == nil) != recovers {
							t.Errorf("got %v", err)
						}
						// Other services can still work, so this does not end the command.
						if _, stop := errors.AsType[*importreport.StopError](err); stop {
							t.Errorf("an outage counts as a limit: %v", err)
						}
						if waited := time.Since(start); requests != tt.requests || waited != tt.waited || waits.total-waits.left() != waited {
							t.Errorf("%d requests in %s, want %d in %s; %s of the budget are left", requests, waited, tt.requests, tt.waited, waits.left())
						}
					})
				})
			}
		}
	}
}

func TestWaitDuringAnOutageEndsWithTheCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := limitedClient(t, NewRateLimitWait(DefaultRateLimitWait), nil, func(w http.ResponseWriter, _ *http.Request) {
			answer(w, 503, "", "Retry-After", "60")
		})
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		start := time.Now()
		if _, err := createMembershipsResources(ctx, client, "demo"); !errors.Is(err, context.Canceled) || time.Since(start) != time.Second {
			t.Errorf("stopped after %s: %v", time.Since(start), err)
		}
	})
}

// refused checks the message, which must tell when to try again.
func refused(t *testing.T, err error, until time.Time) {
	t.Helper()
	text := importreport.ProviderFailure("resource discovery", err).Error()
	if importreport.ReasonFor(err, "") != importreport.ReasonRateLimit || !strings.HasPrefix(text, "resource discovery failed (rate_limit): GitHub limits the request rate until "+until.UTC().Format(time.RFC3339)) ||
		!strings.Contains(text, "--rate-limit-wait") {
		t.Errorf("got %s, want a refusal until %s", text, until.UTC().Format(time.RFC3339))
	}
	if _, ok := errors.AsType[*importreport.StopError](err); !ok {
		t.Errorf("the refusal does not end the command: %v", err)
	}
}

func TestRateLimitBudgetIsCumulative(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests := 0
		waits := NewRateLimitWait(DefaultRateLimitWait)
		client := limitedClient(t, waits, nil, func(w http.ResponseWriter, _ *http.Request) {
			if requests++; requests%2 == 1 {
				answer(w, 403, secondaryLimit, "Retry-After", "180")
				return
			}
			answer(w, 200, `[]`)
		})
		start := time.Now()
		if _, err := createMembershipsResources(t.Context(), client, "one"); err != nil {
			t.Fatal(err)
		}
		_, err := createMembershipsResources(t.Context(), client, "two")
		refused(t, err, start.Add(6*time.Minute))
		// The next service must not ask again before that time.
		_, err = createMembershipsResources(t.Context(), client, "three")
		refused(t, err, start.Add(6*time.Minute))
		if time.Since(start) != 3*time.Minute || requests != 3 || waits.left() != 2*time.Minute {
			t.Errorf("%d requests in %s, with %s left", requests, time.Since(start), waits.left())
		}
	})
}

func TestHourlyLimitIsRefusedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests := 0
		handler := func(w http.ResponseWriter, _ *http.Request) {
			if requests++; requests%2 == 1 {
				answer(w, 403, primaryLimit, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(50*time.Minute))
				return
			}
			answer(w, 200, `[]`)
		}
		start := time.Now()
		_, err := createMembershipsResources(t.Context(), limitedClient(t, NewRateLimitWait(DefaultRateLimitWait), nil, handler), "demo")
		refused(t, err, start.Add(50*time.Minute))
		if requests != 1 || time.Since(start) != 0 {
			t.Errorf("%d requests in %s", requests, time.Since(start))
		}
		requests = 0
		if _, err := createMembershipsResources(t.Context(), limitedClient(t, NewRateLimitWait(time.Hour), nil, handler), "demo"); err != nil || time.Since(start) != 50*time.Minute+time.Second {
			t.Errorf("a longer budget ended after %s: %v", time.Since(start), err)
		}
	})
}

// The message must name the time that GitHub named, whatever the local clock says.
func TestRefusalUsesTheClockOfGitHub(t *testing.T) {
	const skew = time.Hour
	for name, tt := range map[string]struct {
		headers []string
		until   time.Duration // by the clock of the server
	}{
		"reset":             {[]string{"X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "RESET"}, 10 * time.Minute},
		"Retry-After":       {[]string{"Retry-After", "600"}, 10 * time.Minute},
		"no time at all":    {nil, time.Minute},
		"the later of both": {[]string{"Retry-After", "1200", "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "RESET"}, 20 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := time.Now().Add(skew)
				client := limitedClient(t, NewRateLimitWait(0), nil, func(w http.ResponseWriter, _ *http.Request) {
					headers := []string{"Date", server.UTC().Format(http.TimeFormat)}
					for _, header := range tt.headers {
						if header == "RESET" {
							header = resetIn(skew + 10*time.Minute)
						}
						headers = append(headers, header)
					}
					answer(w, 403, secondaryLimit, headers...)
				})
				_, err := createMembershipsResources(t.Context(), client, "demo")
				refused(t, err, server.Add(tt.until))
			})
		})
	}
}

func TestRepeatedLimitsEnd(t *testing.T) {
	for name, tt := range map[string]struct {
		headers  []string
		requests int
		waited   time.Duration
	}{
		"waits grow until the budget ends": {nil, 3, 3 * time.Minute},
		"short waits end too":              {[]string{"Retry-After", "1"}, maxLimitedAttempts, (maxLimitedAttempts - 1) * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				client := limitedClient(t, NewRateLimitWait(DefaultRateLimitWait), nil, func(w http.ResponseWriter, _ *http.Request) {
					requests++
					answer(w, 403, secondaryLimit, tt.headers...)
				})
				start := time.Now()
				_, err := createMembershipsResources(t.Context(), client, "demo")
				if importreport.ReasonFor(err, "") != importreport.ReasonRateLimit || requests != tt.requests || time.Since(start) != tt.waited {
					t.Errorf("%d requests in %s, want %d in %s: %v", requests, time.Since(start), tt.requests, tt.waited, err)
				}
			})
		})
	}
}

func TestWorkersShareOneWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		end := time.Now().Add(2 * time.Minute)
		var mu sync.Mutex
		accepted, limited := 0, 0
		waits := NewRateLimitWait(DefaultRateLimitWait)
		client := limitedClient(t, waits, nil, func(w http.ResponseWriter, _ *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			if time.Now().Before(end) {
				limited++
				answer(w, 403, primaryLimit, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", strconv.FormatInt(end.Unix(), 10))
				return
			}
			accepted++
			answer(w, 200, `[]`)
		})
		var workers sync.WaitGroup
		for i := range 20 {
			workers.Go(func() {
				time.Sleep(time.Duration(i) * time.Second)
				if _, err := createMembershipsResources(t.Context(), client, fmt.Sprint("owner", i)); err != nil {
					t.Error(err)
				}
			})
		}
		start := time.Now()
		workers.Wait()
		if limited != 1 || accepted != 20 {
			t.Errorf("%d requests during the limit, and %d after it", limited, accepted)
		}
		if spent := waits.total - waits.left(); spent != 121*time.Second || time.Since(start) != spent {
			t.Errorf("the wait of %s cost %s", time.Since(start), spent)
		}
	})
}

func TestKindsOfLimitsAreSeparate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var paths []string
		client := limitedClient(t, NewRateLimitWait(DefaultRateLimitWait), nil, func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			if len(paths) == 1 { // This request succeeds, and it is the last one.
				answer(w, 200, `{"data":{}}`, "X-RateLimit-Resource", "graphql", "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(time.Minute))
				return
			}
			if r.URL.Path == "/graphql" {
				answer(w, 200, `{"data":{}}`)
				return
			}
			answer(w, 200, `[]`)
		})
		start := time.Now()
		var page struct{}
		if err := queryGraphQL(t.Context(), client, "query", nil, &page); err != nil || time.Since(start) != 0 {
			t.Fatalf("after %s: %v", time.Since(start), err)
		}
		if _, err := createMembershipsResources(t.Context(), client, "demo"); err != nil || time.Since(start) != 0 {
			t.Fatalf("REST waited %s for GraphQL: %v", time.Since(start), err)
		}
		if err := queryGraphQL(t.Context(), client, "query", nil, &page); err != nil || time.Since(start) != 61*time.Second {
			t.Errorf("GraphQL waited %s", time.Since(start))
		}
	})
}

func TestRateLimitWaitEndsWithTheCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		requests := 0
		client := limitedClient(t, NewRateLimitWait(DefaultRateLimitWait), nil, func(w http.ResponseWriter, _ *http.Request) {
			requests++
			answer(w, 403, secondaryLimit, "Retry-After", "60")
		})
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(5*time.Second, cancel)
		start := time.Now()
		if _, err := createMembershipsResources(ctx, client, "demo"); !errors.Is(err, context.Canceled) || time.Since(start) != 5*time.Second || requests != 1 {
			t.Errorf("%d requests in %s: %v", requests, time.Since(start), err)
		}
		ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		_, err := createMembershipsResources(ctx, client, "demo")
		refused(t, err, start.Add(time.Minute))
		if time.Since(start) != 5*time.Second {
			t.Errorf("waited %s for a deadline before the end of the limit", time.Since(start))
		}
	})
}

type hourlyTokens struct{ start time.Time }

func (s hourlyTokens) Token() (*oauth2.Token, error) {
	hour := time.Since(s.start).Truncate(time.Hour)
	return &oauth2.Token{AccessToken: hour.String(), Expiry: s.start.Add(hour + time.Hour)}, nil
}

func TestTokenIsRenewedAfterALongWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var sent []string
		tokens := oauth2.ReuseTokenSource(nil, hourlyTokens{time.Now()})
		client := limitedClient(t, NewRateLimitWait(2*time.Hour), tokens, func(w http.ResponseWriter, r *http.Request) {
			if sent = append(sent, r.Header.Get("Authorization")); len(sent) == 1 {
				answer(w, 403, primaryLimit, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetIn(time.Hour))
				return
			}
			answer(w, 200, `[]`)
		})
		if _, err := createMembershipsResources(t.Context(), client, "demo"); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(sent, []string{"Bearer 0s", "Bearer 1h0m0s"}) {
			t.Errorf("sent %q", sent)
		}
	})
}

// The clients that services create must leave every limit to the budget.
func TestServicesStopWithoutABudget(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "4102444800")
		next := 2
		if r.URL.Query().Has("page") {
			next = 0
		}
		writeGitHubTestPage(w, r, "http://"+r.Host, next, `[{"login":"one"}]`)
	}))
	defer server.Close()
	p := GithubProvider{owner: "demo", token: "test-token", baseURL: server.URL, RateLimitWait: NewRateLimitWait(0)}
	if err := p.InitService("members", false); err != nil {
		t.Fatal(err)
	}
	refused(t, p.GetService().InitResources(), time.Unix(4102444800, 0))
	refused(t, p.PrepareImport(t.Context(), []string{"members"}), time.Unix(4102444800, 0))
	if requests != 1 {
		t.Errorf("sent %d requests, want only the first page", requests)
	}
}

// A repository can have the name of the GraphQL endpoint.
func TestRepositoryNamedGraphQL(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"name":"graphql","errors":[{"type":"RATE_LIMITED"}]}`))
	}))
	defer server.Close()
	for _, base := range []string{server.URL, server.URL + "/api/v3/"} {
		requests = 0
		service := GithubService{}
		service.SetArgs(map[string]any{"app_id": int64(0), "installation_id": int64(0), "pem": "", "token": "test-token", "base_url": base, "rate_limit_wait": NewRateLimitWait(0)})
		client, err := service.createClient()
		if err != nil {
			t.Fatal(err)
		}
		if repo, _, err := client.Repositories.Get(t.Context(), "acme", "graphql"); err != nil || repo.GetName() != "graphql" || requests != 1 {
			t.Errorf("read %q in %d requests: %v", repo.GetName(), requests, err)
		}
		var data struct{}
		refusal := queryGraphQL(t.Context(), client, "query{viewer{login}}", nil, &data)
		if _, ok := errors.AsType[*importreport.StopError](refusal); !ok {
			t.Errorf("GraphQL at %s: %v", base, refusal)
		}
	}
}
