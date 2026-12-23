// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
)

// Keep the legacy clientset lookup in tests only. A scheme-only registration
// must not turn an unsupported API into a native Terraform resource.
func TestNativeListsMatchClientset(t *testing.T) {
	client := reflect.TypeFor[kubernetes.Interface]()
	for gvk := range scheme.Scheme.AllKnownTypes() {
		kind, list := strings.CutSuffix(gvk.Kind, "List")
		if !list || kind == "" || !isNativeAPIGroup(gvk.Group) || !scheme.Scheme.Recognizes(gvk.GroupVersion().WithKind(kind)) {
			continue
		}
		group, _, _ := strings.Cut(gvk.Group, ".")
		if group == "" {
			group = "core"
		}
		getter := strings.ToUpper(group[:1]) + group[1:] + strings.ToUpper(gvk.Version[:1]) + gvk.Version[1:]
		api, ok := client.MethodByName(getter)
		if ok {
			_, ok = api.Type.Out(0).MethodByName(nativeCollection(kind))
		}
		if got := supportsTypedClientResource(gvk.Group, gvk.Version, kind); got != ok {
			t.Errorf("native registration for %s = %t; generated client = %t", gvk, got, ok)
		}
	}
}

func TestNativeListNegotiatesMetadata(t *testing.T) {
	for _, tc := range []struct{ group, version, kind, path, typ string }{
		{"", "v1", "Secret", "/api/v1/secrets", "kubernetes_secret_v1"},
		{"", "v1", "Endpoints", "/api/v1/endpoints", "kubernetes_endpoints_v1"},
		{"networking.k8s.io", "v1", "Ingress", "/apis/networking.k8s.io/v1/ingresses", "kubernetes_ingress_v1"},
		{"networking.k8s.io", "v1", "NetworkPolicy", "/apis/networking.k8s.io/v1/networkpolicies", "kubernetes_network_policy_v1"},
		{"apps", "v1beta2", "Deployment", "/apis/apps/v1beta2/deployments", "kubernetes_deployment"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != tc.path || !strings.Contains(r.Header.Get("Accept"), "as=PartialObjectMetadataList") {
					t.Errorf("unexpected list: %s %s %s", r.Method, r.URL.Path, r.Header.Get("Accept"))
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"apiVersion":"meta.k8s.io/v1","kind":"PartialObjectMetadataList","items":[
					{"metadata":{"name":"retained","namespace":"team"}},
					{"metadata":{"name":"owned","namespace":"team","ownerReferences":[{"name":"owner"}]}}
				]}`)
			}))
			defer server.Close()
			kind := Kind{Group: tc.group, Version: tc.version, Name: tc.kind, ResourceName: "alias", Namespaced: true, TerraformType: tc.typ}
			if err := kind.initTypedResources(metadata.NewForConfigOrDie(&rest.Config{Host: server.URL})); err != nil {
				t.Fatal(err)
			}
			assertResourceIDs(t, kind.Resources, []string{"team/retained"})
			if tc.kind == "Secret" && kind.Resources[0].InstanceState.Meta[tfcompat.MetaKeyImportBeforeRead] != true {
				t.Fatal("secret lost its provider import-before-read policy")
			}
		})
	}
}
