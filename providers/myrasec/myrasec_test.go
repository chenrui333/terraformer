package myrasec

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	mgo "github.com/Myra-Security-GmbH/myrasec-go/v2"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
)

func TestMyrasecProviderRegistration(t *testing.T) {
	provider := &MyrasecProvider{}

	if err := provider.Init(nil); err != nil {
		t.Fatalf("Init returned error: %v", err)
	}
	if got := provider.GetName(); got != "myrasec" {
		t.Fatalf("GetName() = %q, want %q", got, "myrasec")
	}
	if providerData := provider.GetProviderData(); len(providerData) != 0 {
		t.Fatalf("GetProviderData() = %#v, want empty map", providerData)
	}
	if connections := provider.GetResourceConnections(); len(connections) != 0 {
		t.Fatalf("GetResourceConnections() = %#v, want empty map", connections)
	}

	wantServices := map[string]reflect.Type{
		"cache_setting": reflect.TypeOf(&CacheSettingGenerator{}),
		"dns_record":    reflect.TypeOf(&DNSGenerator{}),
		"domain":        reflect.TypeOf(&DomainGenerator{}),
		"error_page":    reflect.TypeOf(&ErrorPageGenerator{}),
		"ip_filter":     reflect.TypeOf(&IPFilterGenerator{}),
		"maintenance":   reflect.TypeOf(&MaintenanceGenerator{}),
		"redirect":      reflect.TypeOf(&RedirectGenerator{}),
		"settings":      reflect.TypeOf(&SettingsGenerator{}),
		"waf_rule":      reflect.TypeOf(&WafRuleGenerator{}),
	}
	services := provider.GetSupportedService()
	if len(services) != len(wantServices) {
		t.Fatalf("GetSupportedService() returned %d services, want %d", len(services), len(wantServices))
	}
	for name, wantType := range wantServices {
		service, ok := services[name]
		if !ok {
			t.Fatalf("supported services missing %q", name)
		}
		if gotType := reflect.TypeOf(service); gotType != wantType {
			t.Fatalf("service %q type = %v, want %v", name, gotType, wantType)
		}
	}

	if err := provider.InitService("domain", true); err != nil {
		t.Fatalf("InitService(domain) returned error: %v", err)
	}
	service := provider.GetService()
	if service == nil {
		t.Fatal("InitService(domain) left provider service nil")
	}
	if got := service.GetName(); got != "domain" {
		t.Fatalf("selected service name = %q, want %q", got, "domain")
	}
	if got := service.GetProviderName(); got != "myrasec" {
		t.Fatalf("selected service provider = %q, want %q", got, "myrasec")
	}

	if err := provider.InitService("missing", false); err == nil {
		t.Fatal("InitService(missing) returned nil error")
	}
}

func TestNormalizeMyrasecAPIBaseURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "plain", in: "https://api.example.test", want: "https://api.example.test/%s"},
		{name: "plain with slash", in: "https://api.example.test/", want: "https://api.example.test/%s"},
		{name: "path", in: "https://api.example.test/custom", want: "https://api.example.test/custom/%s"},
		{name: "sdk format", in: "https://api.example.test/%s", want: "https://api.example.test/%s"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeMyrasecAPIBaseURL(tt.in); got != tt.want {
				t.Fatalf("normalizeMyrasecAPIBaseURL(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestInitializeAPI(t *testing.T) {
	t.Run("missing credentials", func(t *testing.T) {
		t.Setenv("MYRASEC_API_KEY", "")
		t.Setenv("MYRASEC_API_SECRET", "")
		t.Setenv("MYRASEC_API_BASE_URL", "")

		api, err := (&MyrasecService{}).initializeAPI()
		if err == nil {
			t.Fatal("initializeAPI() returned nil error")
		}
		if api != nil {
			t.Fatalf("initializeAPI() api = %#v, want nil", api)
		}
	})

	t.Run("plain base URL", func(t *testing.T) {
		t.Setenv("MYRASEC_API_KEY", "key")
		t.Setenv("MYRASEC_API_SECRET", "secret")
		t.Setenv("MYRASEC_API_BASE_URL", "https://myra.example.test/api")

		api, err := (&MyrasecService{}).initializeAPI()
		if err != nil {
			t.Fatalf("initializeAPI() returned error: %v", err)
		}
		if got, want := api.BaseURL, "https://myra.example.test/api/%s"; got != want {
			t.Fatalf("api.BaseURL = %q, want %q", got, want)
		}
	})

	t.Run("empty base URL keeps SDK default", func(t *testing.T) {
		t.Setenv("MYRASEC_API_KEY", "key")
		t.Setenv("MYRASEC_API_SECRET", "secret")
		t.Setenv("MYRASEC_API_BASE_URL", "")

		defaultAPI, err := mgo.New("key", "secret")
		if err != nil {
			t.Fatalf("mgo.New() returned error: %v", err)
		}
		api, err := (&MyrasecService{}).initializeAPI()
		if err != nil {
			t.Fatalf("initializeAPI() returned error: %v", err)
		}
		if got, want := api.BaseURL, defaultAPI.BaseURL; got != want {
			t.Fatalf("api.BaseURL = %q, want SDK default %q", got, want)
		}
	})
}

func TestDomainGeneratorInitResourcesUsesPlainBaseURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/domains" {
			t.Fatalf("request path = %q, want %q", r.URL.Path, "/domains")
		}
		assertQueryValue(t, r, "page", "1")
		assertQueryValue(t, r, "pageSize", "250")
		writeMyrasecData(t, w, `[{"id":42,"name":"example.com"}]`)
	}))
	t.Cleanup(server.Close)

	t.Setenv("MYRASEC_API_KEY", "key")
	t.Setenv("MYRASEC_API_SECRET", "secret")
	t.Setenv("MYRASEC_API_BASE_URL", server.URL)

	generator := &DomainGenerator{}
	if err := generator.InitResources(); err != nil {
		t.Fatalf("InitResources() returned error: %v", err)
	}

	resources := generator.GetResources()
	if len(resources) != 1 {
		t.Fatalf("InitResources() produced %d resources, want 1", len(resources))
	}
	assertResource(t, resources[0], "42", terraformutils.TfSanitize("example.com_42"), "myrasec_domain", map[string]string{}, []string{"^metadata"})
}

func TestCreateDomainResource(t *testing.T) {
	generator := &DomainGenerator{}
	err := generator.createDomainResource(t.Context(), nil, mgo.Domain{ID: 42, Name: "example.com"})
	if err != nil {
		t.Fatalf("createDomainResource() returned error: %v", err)
	}

	resources := generator.GetResources()
	if len(resources) != 1 {
		t.Fatalf("createDomainResource() produced %d resources, want 1", len(resources))
	}
	assertResource(t, resources[0], "42", terraformutils.TfSanitize("example.com_42"), "myrasec_domain", map[string]string{}, []string{"^metadata"})
}

func TestDomainPausedStateAndConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name string
		attr *configschema.Attribute
	}{
		{"deprecated", &configschema.Attribute{Type: cty.Bool, Optional: true, Deprecated: true}},
		{"managed", &configschema.Attribute{Type: cty.Bool, Optional: true}},
		{"removed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &DomainGenerator{}
			if err := g.createDomainResource(t.Context(), nil, mgo.Domain{ID: 42, Name: "example.com"}); err != nil {
				t.Fatal(err)
			}
			g.seedDeprecatedPaused(tc.attr)
			r := &g.Resources[0]
			attrs := r.InstanceState.Attributes
			if tc.attr == nil {
				if _, ok := attrs["paused"]; ok {
					t.Fatal("seeded paused after removal from schema")
				}
				return
			}

			typ := cty.Object(map[string]cty.Type{"id": cty.String, "name": cty.String, "paused": cty.Bool})
			prior, err := r.InstanceState.AttrsAsObjectValue(typ)
			if err != nil {
				t.Fatal(err)
			}
			paused := prior.GetAttr("paused")
			if tc.attr.Deprecated {
				if !paused.RawEquals(cty.False) {
					t.Fatalf("prior paused = %#v, want false rather than null", paused)
				}
			} else {
				if !paused.IsNull() {
					t.Fatalf("unexpected prior paused = %#v for managed attribute", paused)
				}
				// Older provider reads set this flag from the domain response.
				attrs["paused"] = "true"
			}
			attrs["name"] = "example.com"
			var ignore []*regexp.Regexp
			for _, pattern := range r.IgnoreKeys {
				ignore = append(ignore, regexp.MustCompile(pattern))
			}
			if err := r.ParseTFstate(terraformutils.NewFlatmapParser(attrs, ignore, nil), typ); err != nil {
				t.Fatal(err)
			}
			if got, ok := r.Item["paused"]; ok == tc.attr.Deprecated || (ok && got != "true") {
				t.Fatalf("unexpected paused configuration: %#v", r.Item)
			}
		})
	}
}

func TestCreateResourcesPerDomainPaginationEmptyAndError(t *testing.T) {
	t.Run("paginates until short page", func(t *testing.T) {
		var pages []string
		api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/domains" {
				t.Fatalf("request path = %q, want %q", r.URL.Path, "/domains")
			}
			page := r.URL.Query().Get("page")
			pages = append(pages, page)
			assertQueryValue(t, r, "pageSize", "250")
			switch page {
			case "1":
				writeMyrasecData(t, w, domainsJSON(1, 250))
			case "2":
				writeMyrasecData(t, w, domainsJSON(251, 1))
			default:
				t.Fatalf("unexpected page %q", page)
			}
		}))

		var ids []int
		err := createResourcesPerDomain(t.Context(), api, func(_ context.Context, _ *mgo.API, domain mgo.Domain) error {
			ids = append(ids, domain.ID)
			return nil
		})
		if err != nil {
			t.Fatalf("createResourcesPerDomain() returned error: %v", err)
		}
		if got, want := len(ids), 251; got != want {
			t.Fatalf("visited domains = %d, want %d", got, want)
		}
		if got, want := pages, []string{"1", "2"}; !slices.Equal(got, want) {
			t.Fatalf("pages = %v, want %v", got, want)
		}
		if ids[0] != 1 || ids[250] != 251 {
			t.Fatalf("domain ids were not visited in order: first=%d last=%d", ids[0], ids[250])
		}
	})

	t.Run("empty response", func(t *testing.T) {
		api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeMyrasecData(t, w, `[]`)
		}))

		called := false
		err := createResourcesPerDomain(t.Context(), api, func(_ context.Context, _ *mgo.API, _ mgo.Domain) error {
			called = true
			return nil
		})
		if err != nil {
			t.Fatalf("createResourcesPerDomain() returned error: %v", err)
		}
		if called {
			t.Fatal("createResourcesPerDomain() called callback for empty response")
		}
	})

	t.Run("api error", func(t *testing.T) {
		api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeMyrasecError(t, w, "domain list failed")
		}))

		err := createResourcesPerDomain(t.Context(), api, func(_ context.Context, _ *mgo.API, _ mgo.Domain) error {
			t.Fatal("callback must not be called after API error")
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "domain list failed") {
			t.Fatalf("createResourcesPerDomain() error = %v, want domain list failed", err)
		}
	})
}

func TestCreateResourcesPerSubDomainIncludesDomainLevelAndSubdomains(t *testing.T) {
	api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/domains":
			writeMyrasecData(t, w, `[{"id":7,"name":"example.com"}]`)
		case "/domain/7/subdomains":
			writeMyrasecData(t, w, `[{"id":8,"label":"www.example.com","value":"www.example.com.","domainName":"example.com"}]`)
		default:
			t.Fatalf("unexpected request path %q", r.URL.Path)
		}
	}))

	var (
		mu     sync.Mutex
		labels []string
	)
	err := createResourcesPerSubDomain(t.Context(), api, func(_ context.Context, _ *mgo.API, domainID int, vhost mgo.VHost) error {
		mu.Lock()
		defer mu.Unlock()
		labels = append(labels, strconv.Itoa(domainID)+":"+vhost.Label)
		return nil
	}, true)
	if err != nil {
		t.Fatalf("createResourcesPerSubDomain() returned error: %v", err)
	}

	slices.Sort(labels)
	want := []string{"7:ALL-7.", "7:www.example.com"}
	if !slices.Equal(labels, want) {
		t.Fatalf("labels = %v, want %v", labels, want)
	}
}

func TestMyrasecNestedDiscoveryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/domains":
			writeMyrasecData(t, w, `[{"id":7,"name":"example.com"}]`)
		case "/domain/7/subdomains":
			writeMyrasecData(t, w, `[{"id":8,"label":"www.example.com"}]`)
		case "/domain/7/www.example.com/settings":
			cancel()
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("settings request was not cancelled")
			}
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	var g SettingsGenerator
	err := createResourcesPerSubDomain(ctx, api, g.createSettingResources, false)
	if !errors.Is(err, context.Canceled) || len(g.Resources) != 0 {
		t.Fatalf("expected cancellation without resources, got %v and %d resources", err, len(g.Resources))
	}
}

func TestMyrasecNestedDiscoveryPreservesFailure(t *testing.T) {
	api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/domains":
			writeMyrasecData(t, w, `[{"id":7,"name":"example.com"}]`)
		case "/domain/7/subdomains":
			writeMyrasecData(t, w, `[{"id":8,"label":"www.example.com"}]`)
		case "/domain/7/www.example.com/cache-settings":
			writeMyrasecError(t, w, "cache settings denied")
		default:
			t.Errorf("unexpected path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	var g CacheSettingGenerator
	err := createResourcesPerSubDomain(t.Context(), api, g.createCacheSettingResources, false)
	if err == nil || !strings.Contains(err.Error(), "cache settings denied") || !strings.Contains(err.Error(), "www.example.com") {
		t.Fatalf("expected scoped settings error, got %v", err)
	}
}

func TestMyrasecResourceGeneratorsCreateResources(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		response   func(t *testing.T, w http.ResponseWriter)
		checkQuery func(t *testing.T, r *http.Request)
		run        func(api *mgo.API) ([]terraformutils.Resource, error)
		wantID     string
		wantName   string
		wantType   string
		wantAttrs  map[string]string
		wantIgnore []string
	}{
		{
			name: "dns record",
			path: "/domain/7/dns-records",
			response: func(t *testing.T, w http.ResponseWriter) {
				writeMyrasecData(t, w, `[{"id":101,"name":"www.example.com.","value":"127.0.0.1","ttl":300,"recordType":"A"}]`)
			},
			run: func(api *mgo.API) ([]terraformutils.Resource, error) {
				generator := &DNSGenerator{}
				err := generator.createDnsResources(t.Context(), api, mgo.Domain{ID: 7, Name: "example.com"})
				return generator.GetResources(), err
			},
			wantID:   "101",
			wantName: terraformutils.TfSanitize("example.com_101"),
			wantType: "myrasec_dns_record",
			wantAttrs: map[string]string{
				"domain_name": "example.com",
			},
			wantIgnore: []string{"^metadata"},
		},
		{
			name: "cache setting",
			path: "/domain/7/www.example.com/cache-settings",
			response: func(t *testing.T, w http.ResponseWriter) {
				writeMyrasecData(t, w, `[{"id":201}]`)
			},
			run: func(api *mgo.API) ([]terraformutils.Resource, error) {
				generator := &CacheSettingGenerator{}
				err := generator.createCacheSettingResources(t.Context(), api, 7, mgo.VHost{ID: 8, Label: "www.example.com"})
				return generator.GetResources(), err
			},
			wantID:   "201",
			wantName: terraformutils.TfSanitize("www.example.com_201"),
			wantType: "myrasec_cache_setting",
			wantAttrs: map[string]string{
				"subdomain_name": "www.example.com",
			},
			wantIgnore: []string{"^Metadata"},
		},
		{
			name: "redirect",
			path: "/domain/7/redirects/www.example.com",
			response: func(t *testing.T, w http.ResponseWriter) {
				writeMyrasecData(t, w, `[{"id":301,"subDomainName":"www.example.com"}]`)
			},
			run: func(api *mgo.API) ([]terraformutils.Resource, error) {
				generator := &RedirectGenerator{}
				err := generator.createRedirectResources(t.Context(), api, 7, mgo.VHost{ID: 8, Label: "www.example.com"})
				return generator.GetResources(), err
			},
			wantID:   "301",
			wantName: terraformutils.TfSanitize("www.example.com_301"),
			wantType: "myrasec_redirect",
			wantAttrs: map[string]string{
				"subdomain_name": "www.example.com",
			},
		},
		{
			name: "ip filter",
			path: "/domain/7/ip-filters/www.example.com",
			response: func(t *testing.T, w http.ResponseWriter) {
				writeMyrasecData(t, w, `[{"id":401}]`)
			},
			run: func(api *mgo.API) ([]terraformutils.Resource, error) {
				generator := &IPFilterGenerator{}
				err := generator.createIPFilterResources(t.Context(), api, 7, mgo.VHost{ID: 8, Label: "www.example.com"})
				return generator.GetResources(), err
			},
			wantID:   "401",
			wantName: terraformutils.TfSanitize("www.example.com_401"),
			wantType: "myrasec_ip_filter",
			wantAttrs: map[string]string{
				"subdomain_name": "www.example.com",
			},
		},
		{
			name: "maintenance",
			path: "/domain/7/www.example.com/maintenances",
			response: func(t *testing.T, w http.ResponseWriter) {
				writeMyrasecData(t, w, `[{"id":501}]`)
			},
			run: func(api *mgo.API) ([]terraformutils.Resource, error) {
				generator := &MaintenanceGenerator{}
				err := generator.createMaintenanceResources(t.Context(), api, 7, mgo.VHost{ID: 8, Label: "www.example.com"})
				return generator.GetResources(), err
			},
			wantID:   "501",
			wantName: terraformutils.TfSanitize("www.example.com_501"),
			wantType: "myrasec_maintenance",
			wantAttrs: map[string]string{
				"subdomain_name": "www.example.com",
			},
		},
		{
			name: "error page",
			path: "/domain/7/errorpages",
			response: func(t *testing.T, w http.ResponseWriter) {
				writeMyrasecData(t, w, `[{"id":601,"subDomainName":"www.example.com","errorCode":404,"content":"not found"}]`)
			},
			run: func(api *mgo.API) ([]terraformutils.Resource, error) {
				generator := &ErrorPageGenerator{}
				err := generator.createErrorPageResources(t.Context(), api, mgo.Domain{ID: 7, Name: "example.com"})
				return generator.GetResources(), err
			},
			wantID:   "601",
			wantName: terraformutils.TfSanitize("www.example.com_601"),
			wantType: "myrasec_error_page",
			wantAttrs: map[string]string{
				"subdomain_name": "www.example.com",
				"error_code":     "404",
				"content":        "not found",
			},
			wantIgnore: []string{"^metadata"},
		},
		{
			name: "settings",
			path: "/domain/7/www.example.com/settings",
			response: func(t *testing.T, w http.ResponseWriter) {
				w.Header().Set("Content-Type", "application/json")
				if _, err := w.Write([]byte(`{"only_https":true}`)); err != nil {
					t.Fatalf("write response: %v", err)
				}
			},
			checkQuery: func(t *testing.T, r *http.Request) {
				if _, ok := r.URL.Query()["flat"]; !ok {
					t.Fatalf("query = %q, want flat parameter", r.URL.RawQuery)
				}
			},
			run: func(api *mgo.API) ([]terraformutils.Resource, error) {
				generator := &SettingsGenerator{}
				err := generator.createSettingResources(t.Context(), api, 7, mgo.VHost{ID: 8, Label: "www.example.com"})
				return generator.GetResources(), err
			},
			wantID:   "8",
			wantName: terraformutils.TfSanitize("www.example.com_8"),
			wantType: "myrasec_settings",
			wantAttrs: map[string]string{
				"subdomain_name": "www.example.com",
				"only_https":     "true",
			},
		},
		{
			name: "waf rule",
			path: "/domain/7/waf-rules",
			response: func(t *testing.T, w http.ResponseWriter) {
				writeMyrasecData(t, w, `[{"id":701,"subDomainName":"www.example.com"}]`)
			},
			checkQuery: func(t *testing.T, r *http.Request) {
				assertQueryValue(t, r, "subDomain", "www.example.com")
			},
			run: func(api *mgo.API) ([]terraformutils.Resource, error) {
				generator := &WafRuleGenerator{}
				err := generator.createWafRuleResources(t.Context(), api, 7, mgo.VHost{ID: 8, Label: "www.example.com"})
				return generator.GetResources(), err
			},
			wantID:   "701",
			wantName: terraformutils.TfSanitize("www.example.com_701"),
			wantType: "myrasec_waf_rule",
			wantAttrs: map[string]string{
				"subdomain_name": "www.example.com",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tt.path {
					t.Fatalf("request path = %q, want %q", r.URL.Path, tt.path)
				}
				if tt.name != "settings" {
					assertQueryValue(t, r, "page", "1")
					assertQueryValue(t, r, "pageSize", "250")
				}
				if tt.checkQuery != nil {
					tt.checkQuery(t, r)
				}
				tt.response(t, w)
			}))

			resources, err := tt.run(api)
			if err != nil {
				t.Fatalf("generator returned error: %v", err)
			}
			if len(resources) != 1 {
				t.Fatalf("generator produced %d resources, want 1", len(resources))
			}
			assertResource(t, resources[0], tt.wantID, tt.wantName, tt.wantType, tt.wantAttrs, tt.wantIgnore)
		})
	}
}

func TestSettingsGeneratorOnlyHTTPS(t *testing.T) {
	tests := []struct {
		name     string
		response string
		want     string
	}{
		{name: "enabled", response: `{"only_https":true}`, want: "true"},
		{name: "disabled", response: `{"only_https":false}`, want: "false"},
		{name: "omitted", response: `{}`, want: "false"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got, want := r.URL.Path, "/domain/7/www.example.com/settings"; got != want {
					t.Fatalf("request path = %q, want %q", got, want)
				}
				if _, ok := r.URL.Query()["flat"]; !ok {
					t.Fatalf("query = %q, want flat parameter", r.URL.RawQuery)
				}
				w.Header().Set("Content-Type", "application/json")
				if _, err := w.Write([]byte(tt.response)); err != nil {
					t.Fatalf("write response: %v", err)
				}
			}))

			generator := &SettingsGenerator{}
			err := generator.createSettingResources(t.Context(), api, 7, mgo.VHost{ID: 8, Label: "www.example.com"})
			if err != nil {
				t.Fatalf("createSettingResources() error = %v", err)
			}
			resources := generator.GetResources()
			if len(resources) != 1 {
				t.Fatalf("createSettingResources() produced %d resources, want 1", len(resources))
			}
			assertResource(t, resources[0], "8", terraformutils.TfSanitize("www.example.com_8"), "myrasec_settings", map[string]string{
				"subdomain_name": "www.example.com",
				"only_https":     tt.want,
			}, nil)
		})
	}
}

// The provider reads a setting that the level does not store as false, zero or
// empty. Only available_attributes tells it from a stored one.
func TestSettingsHaveOnlyWhatTheLevelStores(t *testing.T) {
	typ := cty.Object(map[string]cty.Type{
		"id": cty.String, "subdomain_name": cty.String, "domain_id": cty.Number, "available_attributes": cty.Set(cty.String),
		"access_log": cty.Bool, "only_https": cty.Bool, "rate_limit": cty.Number, "host_header": cty.String,
		"keep_image_metadata": cty.Set(cty.String), "http_methods": cty.Set(cty.String),
		"myra_ssl_certificate": cty.Set(cty.String), "myra_ssl_certificate_key": cty.Set(cty.String),
	})
	read := func(stored []string, values map[string]string) map[string]string {
		attributes := map[string]string{
			"id": "8", "subdomain_name": "www.example.com", "available_attributes.#": strconv.Itoa(len(stored)),
			"access_log": "false", "only_https": "false", "rate_limit": "0", "host_header": "", "keep_image_metadata.#": "0", "http_methods.#": "0",
			"myra_ssl_certificate.#": "0", "myra_ssl_certificate_key.#": "0",
		}
		for i, name := range stored {
			attributes["available_attributes."+strconv.Itoa(i)] = name
		}
		for name, value := range values {
			attributes[name] = value
		}
		return attributes
	}
	for _, tc := range []struct {
		name       string
		attributes map[string]string
		want       map[string]any
	}{
		{"nothing", read(nil, nil), map[string]any{}},
		{"on", read([]string{"access_log"}, map[string]string{"access_log": "true"}), map[string]any{"access_log": "true"}},
		{"off", read([]string{"access_log"}, nil), map[string]any{"access_log": "false"}},
		{"zero", read([]string{"rate_limit"}, nil), map[string]any{"rate_limit": "0"}},
		{"text", read([]string{"host_header"}, map[string]string{"host_header": "a.example.com"}), map[string]any{"host_header": "a.example.com"}},
		{"set", read([]string{"http_methods"}, map[string]string{"http_methods.#": "1", "http_methods.0": "GET"}), map[string]any{"http_methods": []any{"GET"}}},
		// Provider 1.85.0 lists a certificate and a key that are not set. An empty
		// set in the configuration would override the pair of the parent level.
		{"unset certificate pair", read([]string{"access_log", "myra_ssl_certificate", "myra_ssl_certificate_key"}, nil), map[string]any{"access_log": "false"}},
		{"other empty set", read([]string{"http_methods"}, nil), map[string]any{}},
		// The provider documents this empty set as a value of its own.
		{"empty set", read([]string{"keep_image_metadata"}, nil), map[string]any{"keep_image_metadata": []any{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := terraformutils.NewResource("8", "www", "myrasec_settings", "myrasec", tc.attributes, nil, nil)
			if err := r.ParseTFstate(terraformutils.NewFlatmapParser(tc.attributes, []*regexp.Regexp{regexp.MustCompile("^(id|domain_id|available_attributes)$")}, nil), typ); err != nil {
				t.Fatal(err)
			}
			g := &SettingsGenerator{}
			g.SetResources([]terraformutils.Resource{r})
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			tc.want["subdomain_name"] = "www.example.com"
			if got := g.Resources[0].Item; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("configuration = %v, want %v", got, tc.want)
			}
			if err := (&MyrasecProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"other": g.Resources}); err != nil {
				t.Errorf("a saved plan refuses what the import kept: %v", err)
			}
		})
	}
}

// Saved plans do not run the hook. They can come from an earlier build, and can
// have either form of the state.
func TestSavedSettingsHaveOnlyWhatTheLevelStores(t *testing.T) {
	for _, tc := range []struct {
		name, typed string
		flat        map[string]string
		item        map[string]any
		refused     bool
	}{
		{"stored", `{"available_attributes":["access_log"]}`, nil, map[string]any{"access_log": "false"}, false},
		{"not stored", `{"available_attributes":["access_log"]}`, nil, map[string]any{"access_log": "false", "only_https": "false"}, true},
		{"not stored, flat", "", map[string]string{"available_attributes.#": "0"}, map[string]any{"only_https": "false"}, true},
		{"empty pair", `{"available_attributes":["myra_ssl_certificate"],"myra_ssl_certificate":[]}`, nil, map[string]any{"myra_ssl_certificate": []any{}}, true},
		{"unknown", `{}`, nil, map[string]any{"only_https": "false"}, true},
		{"unknown, flat has the list", `{}`, map[string]string{"available_attributes.#": "1", "available_attributes.0": "only_https"}, map[string]any{"only_https": "false"}, true},
		{"same list in both states", `{"available_attributes":["only_https"]}`, map[string]string{"available_attributes.#": "1", "available_attributes.0": "only_https"}, map[string]any{"only_https": "false"}, false},
		// Terraform publishes the typed state. The flat one can be stale.
		{"only flat state stores it", `{"available_attributes":[]}`, map[string]string{"available_attributes.#": "1", "available_attributes.0": "only_https"}, map[string]any{"only_https": "false"}, true},
		{"flat state is stale", `{"available_attributes":["only_https"]}`, map[string]string{"available_attributes.#": "0"}, map[string]any{"only_https": "false"}, true},
		{"flat count is wrong", "", map[string]string{"available_attributes.#": "0", "available_attributes.0": "only_https"}, map[string]any{"only_https": "false"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := terraformutils.NewResource("8", "www", "myrasec_settings", "myrasec", tc.flat, nil, nil)
			if tc.typed != "" {
				r.InstanceState.TypedAttributes = []byte(tc.typed)
			}
			r.Item = tc.item
			r.Item["subdomain_name"] = "www.example.com"
			err := (&MyrasecProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"other": {r}})
			if (err != nil) != tc.refused || err != nil && !strings.Contains(err.Error(), "regenerate the plan") {
				t.Errorf("error = %v, want a refusal %t", err, tc.refused)
			}
		})
	}
}

// The check for all providers names an incomplete row. It runs later.
func TestSavedSettingsWithoutState(t *testing.T) {
	r := terraformutils.NewResource("8", "www", "myrasec_settings", "myrasec", nil, nil, nil)
	r.InstanceState, r.Item = nil, map[string]any{"only_https": "false"}
	if err := (&MyrasecProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"settings": {r}}); err != nil {
		t.Error(err)
	}
}

// Without the list, nobody can tell a stored setting from an unset one.
func TestSettingsWithoutTheListAreNotImported(t *testing.T) {
	g := &SettingsGenerator{}
	g.SetProviderName("myrasec")
	r := terraformutils.NewResource("8", "www", "myrasec_settings", "myrasec", map[string]string{"access_log": "true"}, nil, nil)
	r.Item = map[string]any{"access_log": "true"}
	g.SetResources([]terraformutils.Resource{r})
	if err := g.PostConvertHook(); err != nil || len(g.Resources) != 0 {
		t.Errorf("kept %d resources, error = %v", len(g.Resources), err)
	}
}

func TestDNSGeneratorPropagatesAPIError(t *testing.T) {
	api := newTestMyrasecAPI(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeMyrasecError(t, w, "dns list failed")
	}))

	generator := &DNSGenerator{}
	err := generator.createDnsResources(t.Context(), api, mgo.Domain{ID: 7, Name: "example.com"})
	if err == nil || !strings.Contains(err.Error(), "dns list failed") {
		t.Fatalf("createDnsResources() error = %v, want dns list failed", err)
	}
	if resources := generator.GetResources(); len(resources) != 0 {
		t.Fatalf("createDnsResources() produced resources after API error: %#v", resources)
	}
}

func newTestMyrasecAPI(t *testing.T, handler http.Handler) *mgo.API {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	api, err := mgo.New("key", "secret")
	if err != nil {
		t.Fatalf("mgo.New() returned error: %v", err)
	}
	api.BaseURL = normalizeMyrasecAPIBaseURL(server.URL)
	api.SetMaxRetries(1)
	api.DisableCaching()
	return api
}

func writeMyrasecData(t *testing.T, w http.ResponseWriter, data string) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprintf(w, `{"error":false,"pageSize":250,"page":1,"count":1,"data":%s}`, data); err != nil {
		t.Fatalf("write response: %v", err)
	}
}

func writeMyrasecError(t *testing.T, w http.ResponseWriter, message string) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	if _, err := fmt.Fprintf(w, `{"error":true,"errorMessage":%q}`, message); err != nil {
		t.Fatalf("write response: %v", err)
	}
}

func domainsJSON(start, count int) string {
	var builder strings.Builder
	builder.WriteByte('[')
	for i := range count {
		if i > 0 {
			builder.WriteByte(',')
		}
		id := start + i
		fmt.Fprintf(&builder, `{"id":%d,"name":"example-%d.com"}`, id, id)
	}
	builder.WriteByte(']')
	return builder.String()
}

func assertResource(t *testing.T, resource terraformutils.Resource, wantID, wantName, wantType string, wantAttrs map[string]string, wantIgnore []string) {
	t.Helper()

	if resource.InstanceState == nil {
		t.Fatal("resource InstanceState is nil")
	}
	if resource.InstanceInfo == nil {
		t.Fatal("resource InstanceInfo is nil")
	}
	if got := resource.InstanceState.ID; got != wantID {
		t.Fatalf("resource ID = %q, want %q", got, wantID)
	}
	if got := resource.ResourceName; got != wantName {
		t.Fatalf("resource name = %q, want %q", got, wantName)
	}
	if got := resource.InstanceInfo.Type; got != wantType {
		t.Fatalf("resource type = %q, want %q", got, wantType)
	}
	if !reflect.DeepEqual(resource.InstanceState.Attributes, wantAttrs) {
		t.Fatalf("resource attrs = %#v, want %#v", resource.InstanceState.Attributes, wantAttrs)
	}
	for _, ignore := range wantIgnore {
		if !slices.Contains(resource.IgnoreKeys, ignore) {
			t.Fatalf("resource ignore keys = %#v, want to contain %q", resource.IgnoreKeys, ignore)
		}
	}
}

func assertQueryValue(t *testing.T, r *http.Request, key, want string) {
	t.Helper()

	if got := r.URL.Query().Get(key); got != want {
		t.Fatalf("query %q = %q, want %q; raw query %q", key, got, want, r.URL.RawQuery)
	}
}
