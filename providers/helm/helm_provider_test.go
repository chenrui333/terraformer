// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProviderInit(t *testing.T) {
	provider := &Provider{}
	if err := provider.Init(nil); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
}

func TestProviderSupportedServices(t *testing.T) {
	provider := &Provider{}
	services := provider.GetSupportedService()
	if _, ok := services["release"]; !ok {
		t.Fatalf("release service not registered: %#v", services)
	}
	if err := provider.InitService("release", false); err != nil {
		t.Fatalf("InitService(release) error = %v", err)
	}
	if provider.GetService() == nil {
		t.Fatal("InitService(release) did not set service")
	}
	if provider.GetService().GetName() != "release" {
		t.Fatalf("service name = %q, want release", provider.GetService().GetName())
	}
	if provider.GetService().GetProviderName() != "helm" {
		t.Fatalf("service provider name = %q, want helm", provider.GetService().GetProviderName())
	}
}

func TestProviderRejectsUnsupportedService(t *testing.T) {
	provider := &Provider{}
	if err := provider.InitService("chart", false); err == nil {
		t.Fatal("expected unsupported service error")
	} else if !strings.Contains(err.Error(), "chart not supported service") {
		t.Fatalf("InitService error = %q, want unsupported service", err)
	}
	if provider.GetService() != nil {
		t.Fatalf("unsupported service left stale service %T", provider.GetService())
	}
}

func TestProviderValidateImportAllowsRelease(t *testing.T) {
	provider := &Provider{}
	if err := provider.ValidateImport([]string{"release"}); err != nil {
		t.Fatalf("ValidateImport(release) error = %v", err)
	}
}

func TestProviderClusterSession(t *testing.T) {
	clearHelmDiscoveryKubeEnv(t)
	t.Setenv("HELM_DRIVER", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/namespaces/kube-system" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"kube-system","uid":"cluster-1"}}`)
	}))
	defer server.Close()
	root := t.TempDir()
	t.Setenv("HOME", root)
	path := filepath.Join(root, ".kube", "config")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const header = "apiVersion: v1\nkind: Config\n"
	contexts := "contexts:\n- name: staging\n  context:\n    cluster: local\ncurrent-context: staging\n"
	clusters := "clusters:\n- name: local\n  cluster:\n    server: " + server.URL + "\n"
	write(path, header+contexts+clusters)
	first, second := filepath.Join(root, "first"), filepath.Join(root, "second")
	write(first, header+contexts)
	write(second, header+clusters)
	sep := string(os.PathListSeparator)
	merged := first + sep + second
	for _, tc := range []struct {
		name, config, single, multiple, want string
	}{
		{"default", "", "", "", "KUBE_CONFIG_PATH=" + path},
		{"standard", path, "", "", "KUBE_CONFIG_PATH=" + path},
		{"merged", merged, "", "", "KUBE_CONFIG_PATHS=" + merged},
		{"empty outer entries", sep + path + sep, "", "", "KUBE_CONFIG_PATH=" + path},
		{"empty provider entry", "missing", "", first + sep + sep + second, "KUBE_CONFIG_PATHS=" + merged},
		{"provider single", "missing", path, "", "KUBE_CONFIG_PATH=" + path},
		{"provider merged", "missing", "", merged, "KUBE_CONFIG_PATHS=" + merged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KUBECONFIG", tc.config)
			t.Setenv("KUBE_CONFIG_PATH", tc.single)
			t.Setenv("KUBE_CONFIG_PATHS", tc.multiple)
			t.Setenv("KUBE_CTX", "staging")
			t.Setenv("HELM_KUBECONTEXT", "other")
			t.Setenv("HELM_KUBETOKEN", "fixture-token")
			p := &Provider{}
			if err := p.PrepareImport(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{tc.want, "KUBE_CTX=staging", "KUBE_HOST=" + server.URL, "KUBE_TOKEN=fixture-token"} {
				if !slices.Contains(p.ImportEnvironment(), want) {
					t.Fatal("plugin did not receive resolved cluster settings")
				}
			}
			if os.Getenv("KUBECONFIG") != tc.config || os.Getenv("HELM_KUBECONTEXT") != "other" || os.Getenv("KUBE_TOKEN") != "" {
				t.Fatal("cluster settings leaked to the host")
			}
			if scope, err := p.VerifiedImportScope(t.Context()); err != nil || len(scope) != 64 {
				t.Fatalf("verification failed: %v", err)
			}
			t.Setenv("HELM_DRIVER", "configmap")
			if _, err := p.VerifiedImportScope(t.Context()); err == nil {
				t.Fatal("accepted a change of release store")
			}
		})
	}
}
