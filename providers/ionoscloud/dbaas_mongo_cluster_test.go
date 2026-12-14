// SPDX-License-Identifier: Apache-2.0

package ionoscloud

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestIonosCloudRejectsUnsupportedSelectors(t *testing.T) {
	p := &IonosCloudProvider{}
	for _, service := range []string{"dataplatform_cluster", "dataplatform_node_pool", "mongo_user", "mongo_cluster_v2", "dbaas_mongo_user", "dbaas_mongo_cluster"} {
		t.Run(service, func(t *testing.T) {
			if err := p.InitService(service, false); err == nil {
				t.Fatalf("accepted unsupported service %s", service)
			}
			if err := p.ValidateFilters(nil, []string{"mongo_cluster", service}); err == nil {
				t.Fatal("accepted mixed service selection")
			}
			for _, filter := range []string{service + "=private-value", "Type=ionoscloud_" + service + ";Name=id;Value=private-value"} {
				err := p.ValidateFilters([]string{filter}, []string{"mongo_cluster"})
				if err == nil || !strings.Contains(err.Error(), "regenerate") || strings.Contains(err.Error(), "private-value") {
					t.Fatalf("expected migration error without filter value, got %v", err)
				}
			}
		})
	}
}

func mongoService(t *testing.T, handler http.HandlerFunc, filters ...string) terraformutils.ServiceGenerator {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	p := &IonosCloudProvider{url: server.URL, token: "test"}
	if err := p.ValidateFilters(filters, []string{"mongo_cluster"}); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService("mongo_cluster", false); err != nil {
		t.Fatal(err)
	}
	service := p.GetService()
	if err := service.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	return service
}

const (
	mongoPath = "/databases/mongodb/clusters"
	mongoID   = "31c0f687-c496-4ccf-a7fa-df2af7b4ac5a"
	mongoJSON = `{"id":"` + mongoID + `","metadata":{"state":"AVAILABLE"},"properties":{"displayName":"dev","location":"de/fra"}}`
)

func TestMongoClusterScopedDiscovery(t *testing.T) {
	for _, filter := range []string{"mongo_cluster=" + mongoID, "Type=ionoscloud_mongo_cluster;Name=id;Value=" + mongoID} {
		s := mongoService(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer test" {
				t.Error("missing token authorization")
			}
			if r.Method != http.MethodGet || r.URL.Path != mongoPath+"/"+mongoID {
				t.Errorf("expected direct cluster read, got %s %s", r.Method, r.URL)
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, mongoJSON)
		}, filter)
		if err := s.InitResources(); err != nil {
			t.Fatal(err)
		}
		s.InitialCleanup()
		rows := s.GetResources()
		if len(rows) != 1 || rows[0].InstanceInfo.Type != "ionoscloud_mongo_cluster" || rows[0].InstanceState.ID != mongoID || rows[0].InstanceState.Attributes["location"] != "de/fra" {
			t.Fatalf("wrong refresh seed: %+v", rows)
		}
	}
}

func TestMongoClusterPaginationAndSizing(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("pagination left the configured API origin")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer other.Close()
	s := mongoService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != mongoPath {
			t.Errorf("unexpected discovery: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("offset") {
		case "0":
			_, _ = fmt.Fprintf(w, `{"items":[{"id":"failed","metadata":{"state":"FAILED"}},{"id":"busy","metadata":{"state":"BUSY"}}],"_links":{"next":"%s/not-clusters?offset=2&limit=2"}}`, other.URL)
		case "2":
			_, _ = fmt.Fprintf(w, `{"items":[%s,%s]}`, mongoJSON, strings.Replace(mongoJSON, mongoID, "other", 1))
		default:
			t.Errorf("unexpected page: %s", r.URL)
			http.NotFound(w, r)
		}
	}, "Type=ionoscloud_mongo_cluster;Name=location;Value=de/fra")
	if err := s.InitResources(); err != nil {
		t.Fatal(err)
	}
	rows := s.GetResources()
	if len(rows) != 2 || rows[0].InstanceState.ID != mongoID || rows[1].InstanceState.ID != "other" || rows[0].ResourceName == rows[1].ResourceName {
		t.Fatalf("expected distinct available clusters: %+v", rows)
	}
	rows[1].InstanceState.Attributes["location"] = "us/ewr"
	s.PostRefreshCleanup()
	rows = s.GetResources()
	if len(rows) != 1 || rows[0].InstanceState.ID != mongoID {
		t.Fatalf("location filter did not narrow discovery: %+v", rows)
	}
}

func TestMongoClusterEndpointAndRateLimit(t *testing.T) {
	if got := mongoClustersURL(""); got != "https://api.ionos.com"+mongoPath {
		t.Fatalf("unexpected default MongoDB endpoint %q", got)
	}
	if got := mongoClustersURL("example.org/proxy/"); got != "https://example.org/proxy"+mongoPath {
		t.Fatalf("unexpected proxy endpoint %q", got)
	}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		user, password, ok := r.BasicAuth()
		if !ok || user != "fixture" || password != "test" || r.URL.RequestURI() != mongoPath+"?offset=0" {
			t.Error("expected basic auth on the configured cluster list endpoint")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if calls == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = fmt.Fprintf(w, `{"items":[%s]}`, mongoJSON)
	}))
	defer server.Close()
	p := &IonosCloudProvider{url: server.URL + "/databases/mongodb/", username: "fixture", password: "test"}
	if err := p.InitService("mongo_cluster", false); err != nil {
		t.Fatal(err)
	}
	s := p.GetService()
	if err := s.InitResources(); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(s.GetResources()) != 1 || s.GetResources()[0].InstanceState.ID != mongoID {
		t.Fatalf("unexpected inventory after %d requests: %+v", calls, s.GetResources())
	}
}

func TestMongoClusterRefusesRedirectAndErrorBodies(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			s := mongoService(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != mongoPath {
					t.Error("followed a redirect with cluster credentials")
				}
				w.Header().Set("Location", "/other")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "private-error-detail")
			})
			err := s.InitResources()
			if err == nil || !strings.Contains(err.Error(), fmt.Sprint(status)) || strings.Contains(err.Error(), "private-error-detail") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestMongoClusterTemplateSizing(t *testing.T) {
	for _, template := range []string{"", "template"} {
		g := &DBaaSMongoClusterGenerator{}
		r := terraformutils.NewSimpleResource(mongoID, "dev", "ionoscloud_mongo_cluster", "ionoscloud", nil)
		r.Item = map[string]any{"cores": 2, "ram": 4096, "storage_size": 5120, "storage_type": "SSD"}
		r.InstanceState.Attributes["cores"] = "2"
		if template != "" {
			r.InstanceState.Attributes["template_id"] = template
			r.Item["template_id"] = template
		}
		g.SetResources([]terraformutils.Resource{r})
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if template != "" && (len(r.Item) != 1 || r.Item["template_id"] != template) || template == "" && len(r.Item) != 4 || r.InstanceState.Attributes["cores"] != "2" {
			t.Fatalf("incorrect sizing for template %q: %+v", template, r.Item)
		}
	}
}

func TestMongoClusterIncompletePagesFail(t *testing.T) {
	for _, page := range []string{`{}`, `{"items":[],"_links":{"next":"?offset=0"}}`, `{"items":[{"metadata":{"state":"AVAILABLE"}}]}`} {
		s := mongoService(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, page)
		})
		if err := s.InitResources(); err == nil {
			t.Errorf("accepted incomplete response %s", page)
		}
	}
}
