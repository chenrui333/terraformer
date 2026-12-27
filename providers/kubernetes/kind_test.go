// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	metadatafake "k8s.io/client-go/metadata/fake"
)

func TestInitTypedResourcesUnsupportedGroup(t *testing.T) {
	kind := &Kind{
		Group:   "example.com",
		Version: "v1",
		Name:    "Widget",
	}

	err := kind.initTypedResources(nil)
	if err == nil {
		t.Fatal("initTypedResources() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "typed client group example.com/v1/Widget is not supported") {
		t.Fatalf("initTypedResources() error = %q, want unsupported group error", err)
	}
}

func TestInitTypedResourcesUnsupportedResource(t *testing.T) {
	kind := &Kind{
		Version: "v1",
		Name:    "NotAResource",
	}

	err := kind.initTypedResources(nil)
	if err == nil {
		t.Fatal("initTypedResources() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "typed client resource v1/NotAResource is not supported") {
		t.Fatalf("initTypedResources() error = %q, want unsupported resource error", err)
	}
}

func TestKindPostConvertWaitOptions(t *testing.T) {
	for _, tc := range []struct{ typ, key string }{
		{"kubernetes_deployment_v1", "wait_for_rollout"},
		{"kubernetes_service_v1", "wait_for_load_balancer"},
		{"kubernetes_secret_v1", "wait_for_service_account_token"},
		{"kubernetes_daemon_set_v1", "wait_for_rollout"},
		{"kubernetes_stateful_set_v1", "wait_for_rollout"},
		{"kubernetes_job_v1", "wait_for_completion"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			kind := &Kind{TerraformType: tc.typ}
			for _, value := range []string{"null", "false", ""} {
				r := terraformutils.NewSimpleResource("sample/web", "web", tc.typ, "kubernetes", nil)
				r.Item = map[string]any{}
				raw := `{"id":"sample/web","timeouts":null,"generation":9007199254740993`
				if value != "" {
					raw += `,"` + tc.key + `":` + value
				}
				if value == "false" {
					r.InstanceState.Attributes[tc.key] = value
					r.Item[tc.key] = false
				}
				r.InstanceState.SetTypedAttributes([]byte(raw + "}"))
				kind.Resources = append(kind.Resources, r)
			}
			if err := kind.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			for i, want := range []string{"true", "false", ""} {
				r := kind.Resources[i]
				var state map[string]json.RawMessage
				if err := json.Unmarshal(r.InstanceState.TypedAttributes, &state); err != nil {
					t.Fatal(err)
				}
				if !r.InstanceState.HasCurrentTypedAttributes() || string(state[tc.key]) != want || r.InstanceState.Attributes[tc.key] != want {
					t.Fatalf("wait option %s: flat and typed state must agree on %q", tc.key, want)
				}
				if string(state["timeouts"]) != "null" || string(state["generation"]) != "9007199254740993" {
					t.Fatal("changed unrelated typed state")
				}
				v, ok := r.Item[tc.key]
				if ok != (want != "") || (ok && v != (want == "true")) {
					t.Fatalf("generated %s = %v, want %q", tc.key, v, want)
				}
			}
		})
	}
}

func TestKindPostConvertOptionalIntegers(t *testing.T) {
	for _, tc := range []struct{ typ, field string }{
		{"kubernetes_deployment_v1", "active_deadline_seconds"},
		{"kubernetes_service_v1", "health_check_node_port"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			for _, value := range []string{"0", "32001"} {
				r := terraformutils.NewSimpleResource("sample/web", "web", tc.typ, "kubernetes", nil)
				spec := map[string]any{tc.field: value, "other": "0"}
				r.Item = map[string]any{"spec": []any{spec}}
				if tc.typ == "kubernetes_deployment_v1" {
					template := r.Item
					r.Item = map[string]any{"spec": []any{map[string]any{"template": []any{template}}}}
				}
				kind := &Kind{TerraformType: tc.typ}
				kind.Resources = []terraformutils.Resource{r}
				if err := kind.PostConvertHook(); err != nil {
					t.Fatal(err)
				}
				got, present := spec[tc.field]
				if present != (value != "0") || (present && got != value) || spec["other"] != "0" {
					t.Fatalf("incorrect configuration for %s = %s: %v", tc.field, value, spec)
				}
			}
		})
	}
}

func TestKindPostConvertEmptyBlocks(t *testing.T) {
	// The flatmap conversion has already dropped every block without values.
	r := terraformutils.NewSimpleResource("sample/isolate", "isolate", "kubernetes_network_policy_v1", "kubernetes", nil)
	r.Item = map[string]any{"spec": []any{map[string]any{
		"policy_types": []any{"Ingress", "Egress"},
		"ingress": []any{map[string]any{"from": []any{
			map[string]any{"ip_block": []any{map[string]any{"cidr": "10.0.0.0/8"}}},
		}}},
	}}}
	r.InstanceState.SetTypedAttributes([]byte(`{"id":"sample/isolate","spec":[{
		"policy_types":["Ingress","Egress"],
		"pod_selector":[{"match_expressions":[],"match_labels":{}}],
		"egress":[{"ports":[],"to":[]}],
		"ingress":[{"ports":[],"from":[
			{"ip_block":[],"namespace_selector":[{"match_expressions":[],"match_labels":null}],"pod_selector":[]},
			{"ip_block":[{"cidr":"10.0.0.0/8","except":[]}],"namespace_selector":[],"pod_selector":[]}]}]}]}`))
	kind := &Kind{TerraformType: "kubernetes_network_policy_v1"}
	kind.Resources = []terraformutils.Resource{r}
	if err := kind.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	empty := []any{map[string]any{}}
	want := map[string]any{"spec": []any{map[string]any{
		"policy_types": []any{"Ingress", "Egress"},
		"pod_selector": empty,
		"egress":       empty,
		"ingress": []any{map[string]any{"from": []any{
			map[string]any{"namespace_selector": empty},
			map[string]any{"ip_block": []any{map[string]any{"cidr": "10.0.0.0/8"}}},
		}}},
	}}}
	if !reflect.DeepEqual(kind.Resources[0].Item, want) {
		t.Fatalf("lost a selector that matches everything: %v", kind.Resources[0].Item)
	}
}

func TestKindPostConvertTemplateMetadata(t *testing.T) {
	template := map[string]any{"spec": []any{map[string]any{"backoff_limit": "4"}}}
	r := terraformutils.NewSimpleResource("sample/report", "report", "kubernetes_cron_job_v1", "kubernetes", nil)
	r.Item = map[string]any{"spec": []any{map[string]any{"job_template": []any{template}}}}
	r.InstanceState.SetTypedAttributes([]byte(`{"id":"sample/report","spec":[{"job_template":[{
		"metadata":[{"annotations":{},"generate_name":"","generation":0,"labels":null,"name":"","namespace":"","resource_version":"","uid":""}],
		"spec":[{"backoff_limit":4}]}]}]}`))
	kind := &Kind{TerraformType: "kubernetes_cron_job_v1"}
	kind.Resources = []terraformutils.Resource{r}
	if err := kind.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	spec := kind.Resources[0].Item["spec"].([]any)[0].(map[string]any)
	got := spec["job_template"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(got["metadata"], []any{map[string]any{}}) || !reflect.DeepEqual(got["spec"], template["spec"]) {
		t.Fatalf("job template lost its required metadata: %v", got)
	}
}

func TestKindSkipsForeignObjects(t *testing.T) {
	helm := metav1.ObjectMeta{
		Namespace: "sample", Name: "chart", Labels: map[string]string{"app.kubernetes.io/managed-by": "Helm"},
		Annotations: map[string]string{"meta.helm.sh/release-name": "demo", "meta.helm.sh/release-namespace": "sample"},
	}
	labelOnly := metav1.ObjectMeta{Namespace: "sample", Name: "rendered", Labels: helm.Labels}
	scheme := runtime.NewScheme()
	scheme.AddKnownTypeWithName(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, &metav1.PartialObjectMetadata{})
	client := metadatafake.NewSimpleMetadataClient(scheme,
		&metav1.PartialObjectMetadata{ObjectMeta: helm},
		&metav1.PartialObjectMetadata{ObjectMeta: labelOnly},
		&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Namespace: "sample", Name: "kube-root-ca.crt"}},
		&metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Namespace: "sample", Name: "sh.helm.release.v1.demo.v1", Labels: map[string]string{"owner": "helm"}}},
	)
	for _, tc := range []struct {
		service string
		ids     []string
		want    []string
	}{
		{want: []string{"sample/rendered"}},
		{service: "deployment_v1", ids: []string{"sample/chart"}, want: []string{"sample/rendered"}},
		{service: "config_map_v1", ids: []string{"sample/chart", "sample/sh.helm.release.v1.demo.v1"}, want: []string{"sample/rendered"}},
	} {
		kind := &Kind{Version: "v1", Name: "ConfigMap", Namespaced: true, TerraformType: "kubernetes_config_map_v1"}
		if tc.ids != nil {
			kind.Filter = []terraformutils.ResourceFilter{{ServiceName: tc.service, FieldPath: "id", AcceptableValues: tc.ids}}
		}
		if err := kind.initTypedResources(client); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range kind.Resources {
			got = append(got, r.InstanceState.ID)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("filter %s=%v selected %v, want %v", tc.service, tc.ids, got, tc.want)
		}
	}
}

func TestManifestDesiredMetadata(t *testing.T) {
	const object = `{"apiVersion":"karpenter.k8s.aws/v1","kind":"EC2NodeClass","metadata":{"name":"worker",
		"finalizers":["karpenter.k8s.aws/termination","example.org/keep"],
		"annotations":{"karpenter.k8s.aws/ec2nodeclass-hash":"123","karpenter.k8s.aws/ec2nodeclass-hash-version":"v3","kubectl.kubernetes.io/last-applied-configuration":"old","example.org/keep":"yes"}},
		"spec":{"role":"worker","associatePublicIPAddress":false}}`
	var manifest map[string]any
	if err := json.Unmarshal([]byte(object), &manifest); err != nil {
		t.Fatal(err)
	}
	r := terraformutils.NewSimpleResource("worker", "worker", manifestTerraformResourceName, "kubernetes", nil)
	r.InstanceState.SetTypedAttributes([]byte(`{"manifest":{"value":` + object + `},"object":{"value":` + object + `}}`))
	r.Item = map[string]any{"manifest": manifest}
	k := &Kind{Group: "karpenter.k8s.aws", Name: "EC2NodeClass", TerraformType: manifestTerraformResourceName}
	k.Resources = []terraformutils.Resource{r}
	if err := k.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	var attrs map[string]map[string]any
	if err := json.Unmarshal(k.Resources[0].InstanceState.TypedAttributes, &attrs); err != nil {
		t.Fatal(err)
	}
	meta := manifest["metadata"].(map[string]any)
	desired, observed := attrs["manifest"]["value"].(map[string]any), attrs["object"]["value"].(map[string]any)
	if typ, _ := json.Marshal(attrs["manifest"]["type"]); !strings.HasPrefix(string(typ), `["object",{"apiVersion":"string"`) {
		t.Errorf("the state lost the type of the manifest: %s", typ)
	}
	if !reflect.DeepEqual(desired, manifest) || !reflect.DeepEqual(meta["annotations"], map[string]any{"example.org/keep": "yes"}) ||
		!reflect.DeepEqual(meta["finalizers"], []any{"example.org/keep"}) || manifest["spec"].(map[string]any)["associatePublicIPAddress"] != false ||
		len(observed["metadata"].(map[string]any)["annotations"].(map[string]any)) != 4 {
		t.Fatalf("desired and observed metadata diverged incorrectly: %v", attrs)
	}
}

func TestExternalSecretsExcludedBeforeDiscovery(t *testing.T) {
	resource := metav1.APIResource{Name: "externalsecrets", Kind: "ExternalSecret", Verbs: metav1.Verbs{"create", "delete", "get", "list", "patch"}}
	if _, _, ok := selectImportResourceName("external-secrets.io", "v1", resource, func(string) bool { return true }); ok {
		t.Fatal("ExternalSecret exposed as a manifest")
	}
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	patch := &MetadataPatch{AttributeName: "annotations"}
	if err := patch.initResources(client, []*metav1.APIResourceList{{GroupVersion: "external-secrets.io/v1", APIResources: []metav1.APIResource{resource}}}); err != nil || len(client.Actions()) != 0 {
		t.Fatalf("metadata patch attempted to read sensitive objects: %v", err)
	}
}

func TestBuiltinObjects(t *testing.T) {
	bootstrap := map[string]string{"kubernetes.io/bootstrapping": "rbac-defaults"}
	for _, tc := range []struct {
		typ  string
		meta metav1.ObjectMeta
		want bool
	}{
		{"kubernetes_cluster_role_v1", metav1.ObjectMeta{Name: "view", Labels: bootstrap}, true},
		{"kubernetes_cluster_role_v1", metav1.ObjectMeta{Name: "view"}, false},
		{"kubernetes_namespace_v1", metav1.ObjectMeta{Name: "kube-system"}, true},
		{"kubernetes_namespace_v1", metav1.ObjectMeta{Name: "kube-tools"}, false},
		{"kubernetes_priority_class_v1", metav1.ObjectMeta{Name: "system-node-critical"}, true},
		{"kubernetes_service_v1", metav1.ObjectMeta{Namespace: "default", Name: "kubernetes"}, true},
		{"kubernetes_service_v1", metav1.ObjectMeta{Namespace: "sample", Name: "kubernetes"}, false},
	} {
		if got := builtinObject(&tc.meta, tc.typ); got != tc.want {
			t.Errorf("%s %s/%s: built-in = %t", tc.typ, tc.meta.Namespace, tc.meta.Name, got)
		}
	}
}

// A filter for one namespace must not report the built-in ones as observed.
func TestSkippedObjectsFollowIDFilters(t *testing.T) {
	const typ = "kubernetes_namespace_v1"
	for filter, want := range map[string][]importreport.Skip{
		"":                            {{Reason: importreport.ReasonOwnership, Type: typ, Objects: 1}, {Reason: importreport.ReasonProviderManaged, Type: typ, Objects: 1}},
		"namespace_v1=missing":        nil,
		"namespace_v1=kube-system":    nil, // selected, so it is imported
		"namespace_v1=release-owned":  {{Reason: importreport.ReasonOwnership, Type: typ, Objects: 1, Requested: true}},
		"config_map_v1=app/something": {{Reason: importreport.ReasonOwnership, Type: typ, Objects: 1}, {Reason: importreport.ReasonProviderManaged, Type: typ, Objects: 1}},
	} {
		s := &KubernetesService{}
		s.SetProviderName("kubernetes")
		if filter != "" {
			if err := s.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		skips := &importreport.Skips{}
		s.CollectSkips(skips)
		owned := &metav1.ObjectMeta{Name: "release-owned", OwnerReferences: []metav1.OwnerReference{{APIVersion: "example.com/v1", Kind: "Stack", Name: "a", Controller: new(true)}}}
		s.skipObject(owned, "", "Namespace", typ, owned.Name, false)
		s.skipObject(&metav1.ObjectMeta{Name: "kube-system"}, "", "Namespace", typ, "kube-system", true)
		if got := skips.All(); !slices.Equal(got, want) {
			t.Errorf("%q: counted %v, want %v", filter, got, want)
		}
	}
}

func TestJobOptionalIntegers(t *testing.T) {
	for mode, kept := range map[string]bool{"NonIndexed": false, "Indexed": true} {
		pod := map[string]any{"active_deadline_seconds": "0"}
		spec := map[string]any{
			"active_deadline_seconds": "0", "backoff_limit": "0", "backoff_limit_per_index": "0", "max_failed_indexes": "0",
			"completion_mode": mode, "template": []any{map[string]any{"spec": []any{pod}}},
		}
		r := terraformutils.NewSimpleResource("sample/report", "report", "kubernetes_cron_job_v1", "kubernetes", nil)
		r.Item = map[string]any{"spec": []any{map[string]any{"job_template": []any{map[string]any{"spec": []any{spec}}}}}}
		kind := &Kind{TerraformType: "kubernetes_cron_job_v1"}
		kind.Resources = []terraformutils.Resource{r}
		if err := kind.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		_, perIndex := spec["backoff_limit_per_index"]
		_, failed := spec["max_failed_indexes"]
		if len(pod) != 0 || spec["active_deadline_seconds"] != nil || spec["backoff_limit"] != "0" || perIndex != kept || failed != kept {
			t.Errorf("%s job options: %v", mode, spec)
		}
	}
}

func TestInitDynamicResources(t *testing.T) {
	gvr := schema.GroupVersionResource{
		Group:    "apiregistration.k8s.io",
		Version:  "v1",
		Resource: "apiservices",
	}
	apiService := newUnstructured("apiregistration.k8s.io/v1", "APIService", "v1.apps.example.com", "")
	ownedAPIService := newUnstructured("apiregistration.k8s.io/v1", "APIService", "owned.example.com", "")
	ownedAPIService.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: "v1",
		Kind:       "ConfigMap",
		Name:       "owner",
		UID:        "owner-uid",
	}})

	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{gvr: "APIServiceList"},
		apiService,
		ownedAPIService,
	)

	kind := &Kind{
		Group:         "apiregistration.k8s.io",
		Version:       "v1",
		Name:          "APIService",
		ResourceName:  "apiservices",
		TerraformType: "kubernetes_api_service_v1",
	}
	if err := kind.initDynamicResources(client); err != nil {
		t.Fatalf("initDynamicResources() error = %v", err)
	}

	if len(kind.Resources) != 1 {
		t.Fatalf("Resources len = %d, want 1", len(kind.Resources))
	}
	resource := kind.Resources[0]
	if resource.InstanceState.ID != "v1.apps.example.com" {
		t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, "v1.apps.example.com")
	}
	if resource.InstanceInfo.Type != "kubernetes_api_service_v1" {
		t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, "kubernetes_api_service_v1")
	}
}

func TestInitDynamicResourcesNamespaced(t *testing.T) {
	gvr := schema.GroupVersionResource{
		Group:    "example.com",
		Version:  "v1",
		Resource: "widgets",
	}
	widget := newUnstructured("example.com/v1", "Widget", "sample", "default")
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{gvr: "WidgetList"},
		widget,
	)

	kind := &Kind{
		Group:        "example.com",
		Version:      "v1",
		Name:         "Widget",
		ResourceName: "widgets",
		Namespaced:   true,
	}
	if err := kind.initDynamicResources(client); err != nil {
		t.Fatalf("initDynamicResources() error = %v", err)
	}

	if len(kind.Resources) != 1 {
		t.Fatalf("Resources len = %d, want 1", len(kind.Resources))
	}
	resource := kind.Resources[0]
	if resource.InstanceState.ID != "default/sample" {
		t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, "default/sample")
	}
	if resource.InstanceInfo.Type != "kubernetes_widget" {
		t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, "kubernetes_widget")
	}
}

func TestInitDynamicResourcesManifestImportID(t *testing.T) {
	gvr := schema.GroupVersionResource{
		Group:    "example.com",
		Version:  "v1",
		Resource: "widgets",
	}
	widget := newUnstructured("example.com/v1", "Widget", "sample", "default")
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{gvr: "WidgetList"},
		widget,
	)

	kind := &Kind{
		Group:         "example.com",
		Version:       "v1",
		Name:          "Widget",
		ResourceName:  "widgets",
		Namespaced:    true,
		TerraformType: manifestTerraformResourceName,
	}
	if err := kind.initDynamicResources(client); err != nil {
		t.Fatalf("initDynamicResources() error = %v", err)
	}

	if len(kind.Resources) != 1 {
		t.Fatalf("Resources len = %d, want 1", len(kind.Resources))
	}
	resource := kind.Resources[0]
	if resource.InstanceState.ID != "apiVersion=example.com/v1,kind=Widget,namespace=default,name=sample" {
		t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, "apiVersion=example.com/v1,kind=Widget,namespace=default,name=sample")
	}
	wantResourceName := terraformutils.TfSanitize("example.com/v1/Widget/default/sample")
	if resource.ResourceName != wantResourceName {
		t.Fatalf("resource name = %q, want %q", resource.ResourceName, wantResourceName)
	}
	if resource.InstanceInfo.Type != manifestTerraformResourceName {
		t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, manifestTerraformResourceName)
	}
}

func TestInitDynamicResourcesManifestSkipsOwnedResources(t *testing.T) {
	gvr := schema.GroupVersionResource{
		Group:    "apps",
		Version:  "v1",
		Resource: "replicasets",
	}
	replicaSet := newUnstructured("apps/v1", "ReplicaSet", "standalone", "default")
	ownedReplicaSet := newUnstructured("apps/v1", "ReplicaSet", "deployment-owned", "default")
	ownedReplicaSet.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: "apps/v1",
		Kind:       "Deployment",
		Name:       "app",
		UID:        "owner-uid",
	}})
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{gvr: "ReplicaSetList"},
		replicaSet,
		ownedReplicaSet,
	)

	kind := &Kind{
		Group:         "apps",
		Version:       "v1",
		Name:          "ReplicaSet",
		ResourceName:  "replicasets",
		Namespaced:    true,
		TerraformType: manifestTerraformResourceName,
	}
	if err := kind.initDynamicResources(client); err != nil {
		t.Fatalf("initDynamicResources() error = %v", err)
	}

	if len(kind.Resources) != 1 {
		t.Fatalf("Resources len = %d, want 1", len(kind.Resources))
	}
	resource := kind.Resources[0]
	if resource.InstanceState.ID != "apiVersion=apps/v1,kind=ReplicaSet,namespace=default,name=standalone" {
		t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, "apiVersion=apps/v1,kind=ReplicaSet,namespace=default,name=standalone")
	}
}

func TestInitDynamicResourcesManifestImportIDClusterScoped(t *testing.T) {
	gvr := schema.GroupVersionResource{
		Group:    "apiextensions.k8s.io",
		Version:  "v1",
		Resource: "customresourcedefinitions",
	}
	crd := newUnstructured("apiextensions.k8s.io/v1", "CustomResourceDefinition", "widgets.example.com", "")
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{gvr: "CustomResourceDefinitionList"},
		crd,
	)

	kind := &Kind{
		Group:         "apiextensions.k8s.io",
		Version:       "v1",
		Name:          "CustomResourceDefinition",
		ResourceName:  "customresourcedefinitions",
		TerraformType: manifestTerraformResourceName,
	}
	if err := kind.initDynamicResources(client); err != nil {
		t.Fatalf("initDynamicResources() error = %v", err)
	}

	if len(kind.Resources) != 1 {
		t.Fatalf("Resources len = %d, want 1", len(kind.Resources))
	}
	if kind.Resources[0].InstanceState.ID != "apiVersion=apiextensions.k8s.io/v1,kind=CustomResourceDefinition,name=widgets.example.com" {
		t.Fatalf("resource ID = %q, want %q", kind.Resources[0].InstanceState.ID, "apiVersion=apiextensions.k8s.io/v1,kind=CustomResourceDefinition,name=widgets.example.com")
	}
	wantResourceName := terraformutils.TfSanitize("apiextensions.k8s.io/v1/CustomResourceDefinition/widgets.example.com")
	if kind.Resources[0].ResourceName != wantResourceName {
		t.Fatalf("resource name = %q, want %q", kind.Resources[0].ResourceName, wantResourceName)
	}
}

func TestManifestResourceNameIncludesKind(t *testing.T) {
	widget := newUnstructured("example.com/v1", "Widget", "sample", "default")
	gadget := newUnstructured("example.com/v1", "Gadget", "sample", "default")
	kind := &Kind{
		Group:         "example.com",
		Version:       "v1",
		Name:          "Widget",
		Namespaced:    true,
		TerraformType: manifestTerraformResourceName,
	}
	widgetName := kind.resourceName(*widget)
	kind.Name = "Gadget"
	gadgetName := kind.resourceName(*gadget)

	if widgetName == gadgetName {
		t.Fatalf("manifest resource names collided: %q", widgetName)
	}
	if widgetName != "example.com/v1/Widget/default/sample" {
		t.Fatalf("widget resource name = %q, want %q", widgetName, "example.com/v1/Widget/default/sample")
	}
	if gadgetName != "example.com/v1/Gadget/default/sample" {
		t.Fatalf("gadget resource name = %q, want %q", gadgetName, "example.com/v1/Gadget/default/sample")
	}
}

func TestInitDynamicResourcesRequiresResourceName(t *testing.T) {
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	kind := &Kind{Name: "APIService"}

	if err := kind.initDynamicResources(client); err == nil {
		t.Fatal("initDynamicResources() error = nil, want error")
	}
}

func newUnstructured(apiVersion, kind, name, namespace string) *unstructured.Unstructured {
	resource := &unstructured.Unstructured{}
	resource.SetAPIVersion(apiVersion)
	resource.SetKind(kind)
	resource.SetName(name)
	resource.SetNamespace(namespace)
	return resource
}
