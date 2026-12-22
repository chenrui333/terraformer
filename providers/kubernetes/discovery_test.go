// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

type catalogWrapper struct {
	schema       providerproto.GetProviderSchemaResponse
	reads, kills int
}

func (w *catalogWrapper) GetSchema() *providerproto.GetProviderSchemaResponse {
	w.reads++
	return &w.schema
}

func (w *catalogWrapper) Kill() { w.kills++ }

func discoveryServer(t *testing.T) (discoveryCalls, objectCalls *atomic.Int32) {
	t.Helper()
	discoveryCalls, objectCalls = new(atomic.Int32), new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api":
			discoveryCalls.Add(1)
			fmt.Fprint(w, `{"kind":"APIVersions","versions":["v1"]}`)
		case "/apis":
			discoveryCalls.Add(1)
			fmt.Fprint(w, `{"kind":"APIGroupList","groups":[]}`)
		case "/api/v1":
			discoveryCalls.Add(1)
			fmt.Fprint(w, `{"kind":"APIResourceList","groupVersion":"v1","resources":[
				{"name":"configmaps","kind":"ConfigMap","namespaced":true,"verbs":["list","get","patch"]}]}`)
		case "/api/v1/configmaps":
			objectCalls.Add(1)
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"ConfigMapList","items":[
				{"metadata":{"namespace":"team","name":"example","labels":{"app":"a"}},"data":{"key":"value"}}]}`)
		default:
			t.Errorf("unexpected Kubernetes request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	useTestCluster(t, server.URL)
	return discoveryCalls, objectCalls
}

func useTestCluster(t *testing.T, url string) {
	t.Helper()
	for _, variable := range os.Environ() {
		if key, _, _ := strings.Cut(variable, "="); strings.HasPrefix(key, "KUBECTL_PLUGINS_GLOBAL_FLAG_") || strings.HasPrefix(key, "KUBE_") {
			t.Setenv(key, "")
		}
	}
	config := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: local
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: local
current-context: test
`, url)
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
}

func TestVerifiedClusterSession(t *testing.T) {
	var replaced atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/namespaces/kube-system" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"kube-system","uid":"cluster-%t"}}`, replaced.Load())
	}))
	defer server.Close()
	useTestCluster(t, server.URL)
	t.Setenv("KUBE_CTX", "test")
	t.Setenv("KUBECTL_PLUGINS_GLOBAL_FLAG_CONTEXT", "other")
	p := &KubernetesProvider{}
	var previous string
	for _, token := range []string{"canary-one", "canary-two"} {
		t.Setenv("KUBE_TOKEN", token)
		if err := p.Init(nil); err != nil {
			t.Fatal(err)
		}
		if _, err := p.VerifiedImportScope(t.Context()); err == nil {
			t.Fatal("accepted an unverified or stale session")
		}
		if err := p.PrepareImport(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(p.ImportEnvironment(), "KUBE_HOST="+server.URL) || !slices.Contains(p.ImportEnvironment(), "KUBE_CTX=test") {
			t.Fatal("plugin targeting did not follow discovery")
		}
		key, err := p.VerifiedImportScope(t.Context())
		if err != nil || len(key) != 64 || (previous != "" && previous != key) {
			t.Fatalf("scope changed on credential rotation: %v", err)
		}
		previous = key
	}
	replaced.Store(true)
	if _, err := p.VerifiedImportScope(t.Context()); err == nil || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("did not reject cluster replacement: %v", err)
	}
}

func TestClusterVerificationFailsClosed(t *testing.T) {
	for _, response := range []string{
		`{"metadata":{"name":"kube-system"}}`,
		`{"metadata":{"name":"other","uid":"other"}}`,
		`{"metadata":{"name":"kube-system","uid":"old","deletionTimestamp":"2026-01-01T00:00:00Z"}}`,
		"denied",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if response == "denied" {
				http.Error(w, "private-canary", http.StatusForbidden)
				return
			}
			fmt.Fprint(w, response)
		}))
		useTestCluster(t, server.URL)
		p := &KubernetesProvider{}
		err := p.PrepareImport(t.Context(), nil)
		server.Close()
		if err == nil || strings.Contains(err.Error(), "private-canary") || p.session != nil {
			t.Fatal("published unverifiable cluster or returned API error body")
		}
	}
}

func TestDiscoverySession(t *testing.T) {
	discoveryCalls, objectCalls := discoveryServer(t)
	p := &KubernetesProvider{}
	if err := p.Init([]string{"true"}); err != nil {
		t.Fatal(err)
	}
	wrapper := &catalogWrapper{}
	wrapper.schema.ResourceTypes = map[string]configschema.Schema{
		"kubernetes_config_map_v1": {},
		configMapDataTerraformType: {},
		labelsTerraformType:        {},
	}
	opens := 0
	p.sessionCatalog().openWrapper = func(verbose bool) (schemaWrapper, error) {
		opens++
		if !verbose {
			t.Error("discovery lost verbose argument")
		}
		return wrapper, nil
	}
	names, err := p.SupportedServiceNames()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"configmapdata", "configmaps", "labels"}) {
		t.Fatalf("unexpected catalog: %v", names)
	}
	if wrapper.kills != 1 || objectCalls.Load() != 0 {
		t.Fatalf("catalog retained plugin or listed objects: kills=%d lists=%d", wrapper.kills, objectCalls.Load())
	}
	// A service must not reopen kubeconfig after discovery or inherit any
	// previously selected generator's mutable state.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	first := p.GetSupportedService()
	first["configmaps"].(*Kind).Name = "wrong"
	delete(first, "labels")
	second := p.GetSupportedService()
	if second["configmaps"].(*Kind).Name != "ConfigMap" || second["labels"] == nil {
		t.Fatal("caller mutated the catalog")
	}
	if err := p.InitService("configmaps", false); err != nil {
		t.Fatal(err)
	}
	p.GetService().SetArgs(map[string]interface{}{"custom": true})
	mapping := terraformutils.NewProvidersMapping(p)
	for _, name := range names {
		if err := p.InitService(name, true); err != nil {
			t.Fatal(err)
		}
		svc := p.GetService()
		mapping.AddService(name, svc)
		if svc.GetName() != name || svc.GetProviderName() != "kubernetes" || len(svc.GetArgs()) != 0 {
			t.Fatalf("bad service selection: %s", name)
		}
		if err := svc.InitResources(); err != nil {
			t.Fatal(err)
		}
		want := "team/example"
		if name == labelsServiceName {
			want = "apiVersion=v1,kind=ConfigMap,namespace=team,name=example"
		}
		assertResourceIDs(t, svc.GetResources(), []string{want})
		if err := p.InitService(name, false); err != nil {
			t.Fatal(err)
		}
		if p.GetService() == svc || len(p.GetService().GetResources()) != 0 {
			t.Fatalf("%s reused mutable generator", name)
		}
	}
	if got := mapping.GetResourcesByService(); len(got) != len(names) || len(got["configmaps"]) != 1 {
		t.Fatal("service reselection discarded discovered resources")
	}
	if opens != 1 || wrapper.reads != 1 || wrapper.kills != 1 || discoveryCalls.Load() != 3 || objectCalls.Load() != 3 {
		t.Fatalf("opens=%d reads=%d kills=%d discovery requests=%d lists=%d", opens, wrapper.reads, wrapper.kills, discoveryCalls.Load(), objectCalls.Load())
	}
	if err := p.InitService("missing", false); err == nil || p.GetService() != nil {
		t.Fatalf("invalid selection kept old service: %v", err)
	}
	if err := p.Init(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SupportedServiceNames(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new import reused old cluster: %v", err)
	}
}

func TestExplicitServicesShareDiscoveryFailure(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer server.Close()
	useTestCluster(t, server.URL)
	p := &KubernetesProvider{}
	if err := p.Init(nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"configmaps", "secrets"} {
		if err := p.InitService(name, false); err == nil || !strings.Contains(err.Error(), "kubernetes API discovery") {
			t.Fatalf("selection error = %v, want discovery failure", err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("discovery requests = %d, want one failed discovery", calls.Load())
	}
}

func TestDiscoveryWrapperFailure(t *testing.T) {
	for _, startup := range []bool{true, false} {
		t.Run(fmt.Sprintf("startup=%t", startup), func(t *testing.T) {
			requests, _ := discoveryServer(t)
			p := &KubernetesProvider{}
			wrapper := &catalogWrapper{}
			wrapper.schema.Diagnostics = providerproto.Diagnostics{{Severity: providerproto.DiagnosticError, Summary: "schema unavailable"}}
			p.sessionCatalog().openWrapper = func(bool) (schemaWrapper, error) {
				if startup {
					return wrapper, errors.New("startup failed")
				}
				return wrapper, nil
			}
			want, reads := "schema unavailable", 1
			if startup {
				want, reads = "startup failed", 0
			}
			if _, err := p.SupportedServiceNames(); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("list error = %v, want %q", err, want)
			}
			if err := p.InitService("configmaps", false); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("selection error = %v, want %q", err, want)
			}
			if requests.Load() != 3 || wrapper.kills != 1 || wrapper.reads != reads {
				t.Fatalf("discovery requests=%d kills=%d reads=%d", requests.Load(), wrapper.kills, wrapper.reads)
			}
		})
	}
}

func TestPreferredResourcesAllGroupsFailed(t *testing.T) {
	failure := &discovery.ErrGroupDiscoveryFailed{Groups: map[schema.GroupVersion]error{
		{Version: "v1"}: errors.New("unavailable"),
	}}
	if _, err := kubernetesPreferredResources(metadataPatchDiscoveryClient{err: failure}); !errors.Is(err, failure) {
		t.Fatalf("empty discovery error = %v, want %v", err, failure)
	}
}

type patchPageTransport func(*http.Request) (*http.Response, error)

func (f patchPageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestPatchListDeadlinePerPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Each page finishes within 30s; the complete snapshot takes 40s.
		client := dynamic.NewForConfigOrDie(&rest.Config{
			Host: "https://cluster.invalid",
			Transport: patchPageTransport(func(req *http.Request) (*http.Response, error) {
				select {
				case <-req.Context().Done():
					return nil, req.Context().Err()
				case <-time.After(20 * time.Second):
				}
				w := httptest.NewRecorder()
				w.Header().Set("Content-Type", "application/json")
				name, next := "one", "page-two"
				if req.URL.Query().Get("continue") == "page-two" {
					name, next = "two", ""
				}
				fmt.Fprintf(w, `{"apiVersion":"v1","kind":"ConfigMapList","metadata":{"continue":%q},
					"items":[{"metadata":{"namespace":"team","name":%q,"labels":{"app":"a"}}}]}`, next, name)
				return w.Result(), nil
			}),
		})
		service := &MetadataPatch{AttributeName: "labels"}
		resource := metav1.APIResource{Name: "configmaps", Kind: "ConfigMap", Namespaced: true}
		version := schema.GroupVersion{Version: "v1"}
		err := service.initResourceList(client, version, resource)
		if err != nil {
			t.Fatal(err)
		}
		assertResourceIDs(t, service.Resources, []string{
			"apiVersion=v1,kind=ConfigMap,namespace=team,name=one",
			"apiVersion=v1,kind=ConfigMap,namespace=team,name=two",
		})
	})
}

func TestPatchListDeadlineStillStopsSlowPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := dynamic.NewForConfigOrDie(&rest.Config{
			Host: "https://cluster.invalid",
			Transport: patchPageTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Get("continue") != "" {
					<-req.Context().Done()
					return nil, req.Context().Err()
				}
				w := httptest.NewRecorder()
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"apiVersion":"v1","kind":"ConfigMapList","metadata":{"continue":"opaque-marker"},"items":[]}`)
				return w.Result(), nil
			}),
		})
		service := &MetadataPatch{AttributeName: "labels"}
		err := service.initResourceList(client, schema.GroupVersion{Version: "v1"}, metav1.APIResource{Name: "configmaps", Kind: "ConfigMap", Namespaced: true})
		if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "opaque-marker") {
			t.Fatalf("want deadline error without a continuation token, got %v", err)
		}
	})
}

func TestDeniedPatchKind(t *testing.T) {
	client := dynamic.NewForConfigOrDie(&rest.Config{
		Host: "https://cluster.invalid",
		Transport: patchPageTransport(func(*http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			http.Error(w, "private-canary", http.StatusForbidden)
			return w.Result(), nil
		}),
	})
	for filter, fails := range map[string]bool{
		"": false,
		"labels='apiVersion=v1,kind=Secret,namespace=team,name=one'":         false,
		"labels='apiVersion=v1,kind=ConfigMap,namespace=team,name=one'":      true,
		"annotations='apiVersion=v1,kind=ConfigMap,namespace=team,name=one'": false,
	} {
		service := &MetadataPatch{AttributeName: "labels"}
		if filter != "" {
			if err := service.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		err := service.initResourceList(client, schema.GroupVersion{Version: "v1"}, metav1.APIResource{Name: "configmaps", Kind: "ConfigMap", Namespaced: true})
		if (err != nil) != fails {
			t.Errorf("filter %q: error = %v, want failure %t", filter, err, fails)
		}
	}
}

func TestPatchServicesRejectIncompleteLists(t *testing.T) {
	lists := []*metav1.APIResourceList{{
		GroupVersion: "apps/v1",
		APIResources: []metav1.APIResource{
			{Name: "deployments", Kind: "Deployment", Namespaced: true, Verbs: []string{"get", "list", "patch"}},
		},
	}}
	for _, name := range []string{"labels", "annotations", "env"} {
		for _, tc := range []struct {
			name  string
			calls int32
			code  int
		}{
			{"initial server error", 1, http.StatusInternalServerError},
			{"continuation denied", 2, http.StatusForbidden},
			{"expired snapshot", 2, http.StatusGone},
			{"repeated continuation", 2, http.StatusOK},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					n := calls.Add(1)
					if n > tc.calls || (n == 2 && r.URL.Query().Get("continue") != "opaque-marker") {
						http.Error(w, "unexpected page", http.StatusBadRequest)
						return
					}
					if n == tc.calls && tc.code != http.StatusOK {
						http.Error(w, "page failed", tc.code)
						return
					}
					fmt.Fprint(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","metadata":{"continue":"opaque-marker"},"items":[
						{"metadata":{"namespace":"team","name":"one","labels":{"app":"a"},"annotations":{"app":"a"}},
						"spec":{"template":{"spec":{"containers":[{"name":"web","env":[{"name":"MODE","value":"test"}]}]}}}}]}`)
				}))
				defer server.Close()
				client := dynamic.NewForConfigOrDie(&rest.Config{Host: server.URL})
				var err error
				var resources []terraformutils.Resource
				if name == "env" {
					service := &Env{}
					err = service.initResources(client, lists)
					resources = service.Resources
				} else {
					service := &MetadataPatch{AttributeName: name}
					err = service.initResources(client, lists)
					resources = service.Resources
				}
				if err == nil || !strings.Contains(err.Error(), "apps/v1/deployments") || strings.Contains(err.Error(), "opaque-marker") {
					t.Fatalf("expected scoped list failure without continuation data, got %v", err)
				}
				if calls.Load() != tc.calls || len(resources) != 0 {
					t.Fatalf("calls=%d resources=%d, want %d calls and no partial resources", calls.Load(), len(resources), tc.calls)
				}
			})
		}
	}
}

func TestKindPagination(t *testing.T) {
	for _, useDynamic := range []bool{false, true} {
		for _, status := range []int{http.StatusOK, http.StatusForbidden, http.StatusGone} {
			t.Run(fmt.Sprintf("dynamic=%t/secondPage=%d", useDynamic, status), func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch calls.Add(1) {
					case 1:
						if r.URL.Query().Get("limit") == "" || r.URL.Query().Get("continue") != "" {
							t.Errorf("bad initial list: %s", r.URL)
						}
						fmt.Fprint(w, `{"apiVersion":"v1","kind":"ConfigMapList","metadata":{"continue":"next+/="},"items":[
							{"metadata":{"namespace":"team","name":"one"}},
							{"metadata":{"namespace":"team","name":"child","ownerReferences":[{"name":"owner"}]}}]}`)
					case 2:
						if r.URL.Query().Get("continue") != "next+/=" {
							t.Errorf("bad continuation: %s", r.URL)
						}
						switch status {
						case http.StatusForbidden:
							http.Error(w, "forbidden", status)
							return
						case http.StatusGone:
							w.WriteHeader(status)
							fmt.Fprint(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","message":"expired","reason":"Expired","code":410}`)
							return
						}
						fmt.Fprint(w, `{"apiVersion":"v1","kind":"ConfigMapList","items":[
							{"metadata":{"namespace":"team","name":"owned","ownerReferences":[{"name":"owner"}]}},
							{"metadata":{"namespace":"team","name":"two"}}]}`)
					default:
						http.Error(w, "unexpected page", http.StatusBadRequest)
					}
				}))
				defer server.Close()

				config := &rest.Config{Host: server.URL}
				kind := Kind{Name: "ConfigMap", ResourceName: "configmaps", Version: "v1", Namespaced: true}
				var err error
				if useDynamic {
					kind.TerraformType = manifestTerraformResourceName
					err = kind.initDynamicResources(dynamic.NewForConfigOrDie(config))
				} else {
					err = kind.initTypedResources(kubernetes.NewForConfigOrDie(config))
				}
				if calls.Load() != 2 {
					t.Fatalf("list calls = %d, want 2", calls.Load())
				}
				if status != http.StatusOK {
					assertResourceIDs(t, kind.Resources, nil)
					if status == http.StatusGone && !apierrors.IsResourceExpired(err) {
						t.Fatalf("second page error = %v, want expired token", err)
					}
					if status == http.StatusForbidden && !apierrors.IsForbidden(err) {
						t.Fatalf("second page error = %v, want forbidden", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				prefix := "team/"
				if useDynamic {
					prefix = "apiVersion=v1,kind=ConfigMap,namespace=team,name="
				}
				assertResourceIDs(t, kind.Resources, []string{prefix + "one", prefix + "two"})
			})
		}
	}
}
