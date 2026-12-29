// SPDX-License-Identifier: Apache-2.0

package fastly

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/zclconf/go-cty/cty"
)

// Each listed request must be made exactly once. Unlisted requests fail,
// including repeated latest-version reads or calls for unselected siblings.
func fixture(t *testing.T, group string, responses map[string]string, filters ...string) terraformutils.ServiceGenerator {
	t.Helper()
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := r.URL.Path
		switch key {
		case "/service":
			key += ":" + r.URL.Query().Get("page")
			if key == "/service:1" && responses["/service:2"] != "" {
				w.Header().Set("Link", `</service?page=2>; rel="next", </service?page=2>; rel="last"`)
			}
		case "/tls/subscriptions", "/tls/activations":
			key += ":" + r.URL.Query().Get("page[number]")
		}
		body, ok := responses[key]
		if !ok || r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		delete(responses, key)
		w.Header().Set("Content-Type", "application/json")
		if body == "forbidden" {
			w.WriteHeader(http.StatusForbidden)
			body = `{"msg":"forbidden"}`
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(func() {
		server.Close()
		for path := range responses {
			t.Errorf("missing request: %s", path)
		}
	})
	t.Setenv("FASTLY_API_URL", server.URL)
	t.Setenv("FASTLY_API_KEY", "fixture-key")
	t.Setenv("FASTLY_CUSTOMER_ID", "customer")
	p := &FastlyProvider{}
	if err := p.Init(nil); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService(group, false); err != nil {
		t.Fatal(err)
	}
	g := p.GetService()
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	return g
}

func discover(t *testing.T, g terraformutils.ServiceGenerator) []terraformutils.Resource {
	t.Helper()
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	return g.GetResources()
}

func TestFastlyVersionedDiscovery(t *testing.T) {
	g := fixture(t, "service_v1", map[string]string{
		"/service:1":                          `[{"id":"svc","type":"vcl"},{"type":"vcl"},{"id":"unknown","type":"other"}]`,
		"/service:2":                          `[{"id":"other","type":"wasm"},{"id":"empty","type":"vcl"}]`,
		"/service/svc/version":                `[{"number":1,"active":true},{"number":9}]`,
		"/service/svc/version/9/dictionary":   `[{"id":"dict"},{"id":"private","write_only":true},{}]`,
		"/service/svc/version/9/acl":          `[{"id":"acl"},{}]`,
		"/service/svc/version/9/snippet":      `[{"id":"dyn","dynamic":1},{"id":"static","dynamic":0},{"dynamic":1}]`,
		"/service/other/version":              `[{"number":3}]`,
		"/service/other/version/3/dictionary": `[{"id":"dict"}]`,
		"/service/empty/version":              `[]`,
	})
	want := map[string]struct {
		typ   string
		attrs map[string]string
	}{
		"svc":        {"fastly_service_vcl", map[string]string{"imported": "true", "activate": "false", "cloned_version": "9"}},
		"svc/dict":   {"fastly_service_dictionary_items", map[string]string{"service_id": "svc", "dictionary_id": "dict", "manage_items": "true"}},
		"svc/acl":    {"fastly_service_acl_entries", map[string]string{"service_id": "svc", "acl_id": "acl", "manage_entries": "true"}},
		"svc/dyn":    {"fastly_service_dynamic_snippet_content", map[string]string{"service_id": "svc", "snippet_id": "dyn"}},
		"other":      {"fastly_service_compute", map[string]string{"imported": "true", "activate": "false", "cloned_version": "3"}},
		"other/dict": {"fastly_service_dictionary_items", map[string]string{"service_id": "other", "dictionary_id": "dict", "manage_items": "true"}},
		"empty":      {"fastly_service_vcl", map[string]string{"imported": "true", "activate": "false"}},
	}
	addresses := map[string]bool{}
	for _, r := range discover(t, g) {
		id := r.InstanceState.ID
		if addresses[r.InstanceInfo.Id] {
			t.Errorf("duplicate Terraform address: %s", r.InstanceInfo.Id)
		}
		addresses[r.InstanceInfo.Id] = true
		w := want[id]
		if r.InstanceInfo.Type != w.typ || !maps.Equal(r.InstanceState.Attributes, w.attrs) {
			t.Errorf("unexpected seed %s %s: %v", id, r.InstanceInfo.Type, r.InstanceState.Attributes)
		}
		if v := w.attrs["cloned_version"]; v != "" && r.InstanceState.Meta["import_id"] != id+"@"+v {
			t.Errorf("unversioned fallback for %s: %v", id, r.InstanceState.Meta)
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Errorf("missing resources: %v", want)
	}
}

// An import can select several services. A filter for one of them must not
// empty the others.
func TestFastlyFilterForAnotherService(t *testing.T) {
	for _, tc := range []struct {
		filter, kind string
		want         bool
	}{
		{"user=x", "service_vcl", true}, {"fastly_service_vcl=x", "user", true}, {"tls_activation=x", "service_acl_entries", true},
		{"service_vcl=x", "service_acl_entries", false}, {"tls_activation=x", "tls_subscription", false},
	} {
		s := &FastlyService{}
		s.SetProviderName("fastly")
		if err := s.ParseFilters([]string{tc.filter}); err != nil {
			t.Fatal(err)
		}
		if got := s.selected(tc.kind, ""); got != tc.want {
			t.Errorf("%s: %s is selected = %t, want %t", tc.filter, tc.kind, got, tc.want)
		}
	}
}

func TestFastlyFilteredDiscovery(t *testing.T) {
	for _, tt := range []struct{ filter, want string }{
		{"service_v1=svc", "svc"},
		{"Type=fastly_service_acl_entries;Name=id;Value=svc/a", "svc/a"},
	} {
		t.Run(tt.filter, func(t *testing.T) {
			responses := map[string]string{
				"/service:1":           `[{"id":"svc","type":"vcl"},{"id":"other","type":"vcl"}]`,
				"/service/svc/version": `[{"number":3}]`,
			}
			if tt.want == "svc/a" {
				responses["/service/svc/version/3/acl"] = `[{"id":"a"},{"id":"b"}]`
			}
			got := discover(t, fixture(t, "service_v1", responses, tt.filter))
			if len(got) != 1 || got[0].InstanceState.ID != tt.want {
				t.Fatalf("unexpected filtered resources: %v", got)
			}
		})
	}
}

func TestFastlyDiscoveryError(t *testing.T) {
	g := fixture(t, "service_v1", map[string]string{
		"/service:1":           `[{"id":"svc","type":"vcl"}]`,
		"/service/svc/version": `forbidden`,
	})
	if err := g.InitResources(); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected version error, got %v", err)
	}
}

func TestFastlyUsers(t *testing.T) {
	resources := discover(t, fixture(t, "user", map[string]string{
		"/customer/customer/users": `[{}, {"id":"usr"}]`,
	}))
	if len(resources) != 1 || resources[0].InstanceInfo.Type != "fastly_user" || resources[0].InstanceState.ID != "usr" {
		t.Fatalf("unexpected users: %v", resources)
	}
}

func TestFastlyTLSOwnership(t *testing.T) {
	resources := discover(t, fixture(t, "tls_subscription", map[string]string{
		"/tls/subscriptions:1": `{"data":[{"type":"tls_subscription","id":"sub","relationships":{"tls_domains":{"data":[{"type":"tls_domain","id":"managed.test"}]}}}]}`,
		"/tls/subscriptions:2": `{"data":[]}`,
		"/tls/activations:1":   `{"data":[{"type":"tls_activation","id":"implicit","relationships":{"tls_domain":{"data":{"type":"tls_domain","id":"managed.test"}}}}]}`,
		"/tls/activations:2":   `{"data":[{"type":"tls_activation","id":"explicit","relationships":{"tls_domain":{"data":{"type":"tls_domain","id":"custom.test"}}}}]}`,
		"/tls/activations:3":   `{"data":[]}`,
	}))
	if len(resources) != 2 || resources[0].InstanceState.ID != "sub" || resources[1].InstanceState.ID != "explicit" {
		t.Fatalf("unexpected TLS resources: %v", resources)
	}
}

func TestFastlyEmptyACLRead(t *testing.T) {
	for _, tt := range []struct {
		body       string
		keep       bool
		incomplete bool
	}{
		{`[]`, true, false},
		{`[{"id":"existing"}]`, false, false},
		{"forbidden", false, true},
		{`[`, false, true},
	} {
		t.Run(tt.body, func(t *testing.T) {
			g := fixture(t, "service_v1", map[string]string{
				"/service:1":                   `[{"id":"svc","type":"vcl"}]`,
				"/service/svc/version":         `[{"number":9}]`,
				"/service/svc/version/9/acl":   `[{"id":"acl"},{"id":"other"}]`,
				"/service/svc/acl/acl/entries": tt.body,
			}, "service_acl_entries=svc/acl:svc/other")
			for _, r := range discover(t, g) {
				r.InstanceState.Attributes["entry.#"] = "1"
				if r.InstanceState.ID == "svc/acl" {
					r.InstanceState.Attributes["entry.#"] = "0"
				}
			}
			pm := terraformutils.NewProvidersMapping(&FastlyProvider{})
			pm.AddService("service_v1", g)
			report := importreport.New()
			pm.CleanupProviders(t.Context(), report, 0)

			kept := map[string]bool{}
			for _, r := range pm.GetResourcesByService()["service_v1"] {
				kept[r.InstanceState.ID] = true
			}
			if !kept["svc/other"] || kept["svc/acl"] != tt.keep {
				t.Fatalf("unexpected ACL ownership: %v", kept)
			}
			if report.HasIncompleteSince(0) != tt.incomplete {
				t.Fatalf("expected incomplete=%t, got events: %+v", tt.incomplete, report.Events)
			}
			if tt.incomplete {
				failures := report.Summary().Failures
				if len(failures) != 1 || failures[0].Service != "service_v1" || !strings.Contains(failures[0].Error, "svc/acl") {
					t.Fatalf("expected verification failure for svc/acl, got %+v", failures)
				}
				if tt.body == "forbidden" && (!strings.Contains(failures[0].Error, "403") || strings.Contains(failures[0].Error, "forbidden")) {
					t.Fatalf("expected HTTP status without response body, got %q", failures[0].Error)
				}
			}
		})
	}
}

func TestFastlyPostConvertSafety(t *testing.T) {
	g := &ServiceV1Generator{}
	for _, attrs := range []map[string]string{
		{"name": "token", "logging_datadog.0.token": "sensitive"},
		{"name": "redacted", "logging_datadog.#": "1", "logging_datadog.0.name": "logs"},
		{"name": "mtls", "backend.0.ssl_client_key": "sensitive"},
		{"name": "redacted-key", "logging_s3.0.name": "logs"},
		{"name": "url", "logging_https.0.url": "https://example.test/ingest?token=private"},
		{"name": "safe", "logging_s3.0.name": "logs", "logging_s3.0.s3_iam_role": "role", "logging_s3.0.s3_secret_key": ""},
	} {
		g.Resources = append(g.Resources, terraformutils.NewResource(attrs["name"], attrs["name"], "fastly_service_vcl", "fastly", attrs, nil, nil))
	}
	for _, count := range []string{"0", "1"} {
		g.Resources = append(g.Resources, terraformutils.NewResource(count, count, "fastly_service_compute", "fastly", map[string]string{"name": "compute", "package.#": count}, nil, nil))
	}
	g.addChild("svc", "unread", "service_dictionary_items", "dictionary_id")
	g.addChild("svc", "missing", "service_dynamic_snippet_content", "snippet_id")
	if err := credentialtest.Convert(g); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "safe" || g.Resources[1].InstanceState.ID != "0" {
		t.Fatalf("expected safe service and package-free Compute only, got %v", g.Resources)
	}
}

func TestFastlyEmptyDictionary(t *testing.T) {
	g := &ServiceV1Generator{}
	g.addChild("svc", "dict", "service_dictionary_items", "dictionary_id")
	r := &g.Resources[0]
	r.InstanceState.Attributes["items.%"] = "0"
	schema := cty.Object(map[string]cty.Type{
		"service_id":    cty.String,
		"dictionary_id": cty.String,
		"manage_items":  cty.Bool,
		"items":         cty.Map(cty.String),
	})
	if err := r.ParseTFstate(terraformutils.NewFlatmapParser(r.InstanceState.Attributes, nil, nil), schema); err != nil {
		t.Fatal(err)
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	hcl, err := terraformutils.HclPrintResource(g.Resources, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`items\s*=\s*\{\}`).Match(hcl) {
		t.Errorf("missing explicit empty dictionary in %s", hcl)
	}
}

func TestFastlyLiteralContent(t *testing.T) {
	g := &ServiceV1Generator{}
	g.addChild("svc", "dict", "service_dictionary_items", "dictionary_id")
	g.addChild("svc", "snippet", "service_dynamic_snippet_content", "snippet_id")
	const original = `${literal} %{if false}`
	for i := range g.Resources {
		r := &g.Resources[i]
		attrs := r.InstanceState.Attributes
		schema := map[string]cty.Type{"service_id": cty.String}
		if i == 0 {
			attrs["items.%"], attrs["items.empty"], attrs["items.example"] = "2", "", original
			schema["items"] = cty.Map(cty.String)
		} else {
			attrs["content"] = ""
			schema["content"] = cty.String
		}
		allow := []*regexp.Regexp{regexp.MustCompile(r.AllowEmptyValues[0])}
		if err := r.ParseTFstate(terraformutils.NewFlatmapParser(attrs, nil, allow), cty.Object(schema)); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	hcl, err := terraformutils.HclPrintResource(g.Resources, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range []string{`empty\s*= ""`, `content\s*= ""`, regexp.QuoteMeta(`"$${literal} %%{if false}"`)} {
		if !regexp.MustCompile(pattern).Match(hcl) {
			t.Errorf("missing %q in %s", pattern, hcl)
		}
	}
	if g.Resources[0].InstanceState.Attributes["items.example"] != original {
		t.Fatal("template escaping changed provider state")
	}
}
