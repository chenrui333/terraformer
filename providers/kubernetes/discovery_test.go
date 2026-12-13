// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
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

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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
		if key, _, _ := strings.Cut(variable, "="); strings.HasPrefix(key, "KUBECTL_PLUGINS_GLOBAL_FLAG_") {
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
		child := mapping.AddServiceToProvider(name)
		if child.GetService() != nil {
			t.Fatal("service copied from base provider")
		}
		if err := child.Init([]string{"true"}); err != nil {
			t.Fatal(err)
		}
		if err := child.InitService(name, true); err != nil {
			t.Fatal(err)
		}
		svc := child.GetService()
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
		if err := child.InitService(name, false); err != nil {
			t.Fatal(err)
		}
		if child.GetService() == svc || len(child.GetService().GetResources()) != 0 {
			t.Fatalf("%s reused mutable generator", name)
		}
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
	mapping := terraformutils.NewProvidersMapping(p)
	for _, name := range []string{"configmaps", "secrets"} {
		child := mapping.AddServiceToProvider(name)
		if err := child.Init(nil); err != nil {
			t.Fatal(err)
		}
		if err := child.InitService(name, false); err == nil || !strings.Contains(err.Error(), "kubernetes API discovery") {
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
			child := p.NewServiceProvider()
			if err := child.InitService("configmaps", false); err == nil || !strings.Contains(err.Error(), want) {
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
