// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestDatadogVerifiedImportScope(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v2/current_user" || r.Header.Get("DD-APPLICATION-KEY") != "fixture-app" {
			t.Errorf("unexpected identity request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		key := r.Header.Get("DD-API-KEY")
		user, org := "user-one", "abc123"
		switch key {
		case "other":
			org = "def456"
		case "missing":
			fmt.Fprint(w, `{"data":{"type":"users","id":"user"},"included":[{"type":"orgs","id":"abc123"}]}`)
			return
		case "empty":
			org = ""
		case "denied":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"errors":["private-response"]}`)
			return
		case "limited":
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"errors":["private-response"]}`)
			return
		case "rotated":
			user = "user-two"
		case "first":
		default:
			t.Error("unexpected discovery key")
		}
		fmt.Fprintf(w, `{"data":{"type":"users","id":"%s","relationships":{"org":{"data":{"type":"orgs","id":"%s"}}}}}`, user, org)
	})
	first := httptest.NewServer(handler)
	defer first.Close()
	second := httptest.NewServer(handler)
	defer second.Close()
	var p DatadogProvider
	scope := func(key, site string) string {
		t.Helper()
		if err := p.Init([]string{key, "fixture-app", site, "false"}); err != nil {
			t.Fatal(err)
		}
		digest, err := p.VerifiedImportScope(t.Context())
		if err != nil || digest == "" {
			t.Fatalf("scope verification failed: %v", err)
		}
		return digest
	}
	original := scope("first", first.URL)
	if scope("rotated", first.URL+"/") != original {
		t.Error("same organization changed ownership on credential rotation")
	}
	if scope("other", first.URL) == original || scope("first", second.URL) == original {
		t.Error("distinct organizations or sites shared ownership")
	}
	for _, key := range []string{"missing", "empty", "denied", "limited"} {
		if err := p.Init([]string{key, "fixture-app", first.URL, "false"}); err != nil {
			t.Fatal(err)
		}
		p.datadogClient.Cfg.RetryConfiguration.BackOffBase = 0
		digest, err := p.VerifiedImportScope(t.Context())
		if digest != "" || err == nil || strings.Contains(err.Error(), "private-response") {
			t.Errorf("%s: expected a sanitized verification failure", key)
		}
		want := importreport.ReasonPublication
		if key == "limited" {
			want = importreport.ReasonRateLimit
		}
		if got := importreport.ReasonFor(err, importreport.ReasonPublication); got != want {
			t.Errorf("%s: reason %q, want %q", key, got, want)
		}
	}
}
