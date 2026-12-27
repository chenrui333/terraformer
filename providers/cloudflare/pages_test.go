// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

type cloudflareResponder func(*http.Request) (int, string)

func (f cloudflareResponder) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := f(r)
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: r,
	}, nil
}

// Pages rejects a page size above 10 for projects and 25 for domains.
func TestPagesRespectsPageLimits(t *testing.T) {
	t.Setenv("CLOUDFLARE_API_TOKEN", "test-token")
	t.Setenv("CLOUDFLARE_ACCOUNT_ID", "account")
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = cloudflareResponder(func(r *http.Request) (int, string) {
		limit := 10
		if strings.HasSuffix(r.URL.Path, "/domains") {
			limit = 25
		}
		query := r.URL.Query()
		if size, _ := strconv.Atoi(query.Get("per_page")); size > limit {
			return http.StatusBadRequest, `{"success":false,"result":null,"errors":[{"code":8000024,"message":"Invalid list options provided."}]}`
		}
		page := query.Get("page")
		info := `"result_info":{"page":` + page + `,"total_pages":2}`
		if limit == 10 {
			return http.StatusOK, `{"success":true,"result":[{"name":"project-` + page + `","domains":[]}],` + info + `}`
		}
		return http.StatusOK, `{"success":true,"result":[{"name":"www` + page + `.example.org"}],` + info + `}`
	})
	var g PagesGenerator
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range g.Resources {
		names = append(names, r.InstanceState.Attributes["name"])
	}
	want := "project-1 www1.example.org www2.example.org project-2 www1.example.org www2.example.org"
	if got := strings.Join(names, " "); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
