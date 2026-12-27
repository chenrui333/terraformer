// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"errors"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestMetadataPatchInitResourcesLabels(t *testing.T) {
	configMap := newUnstructured("v1", "ConfigMap", "app-config", "default")
	configMap.SetLabels(map[string]string{
		"app":   "demo",
		"empty": "",
	})
	noLabels := newUnstructured("v1", "ConfigMap", "no-labels", "default")
	ownedConfigMap := newUnstructured("v1", "ConfigMap", "owned-config", "default")
	ownedConfigMap.SetLabels(map[string]string{"app": "owned"})
	ownedConfigMap.SetOwnerReferences([]metav1.OwnerReference{{
		APIVersion: "v1",
		Kind:       "Pod",
		Name:       "owner",
		UID:        "owner-uid",
	}})
	namespace := newUnstructured("v1", "Namespace", "team-a", "")
	namespace.SetLabels(map[string]string{"team": "a"})

	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			{Version: "v1", Resource: "configmaps"}: "ConfigMapList",
			{Version: "v1", Resource: "namespaces"}: "NamespaceList",
		},
		configMap,
		noLabels,
		ownedConfigMap,
		namespace,
	)
	service := &MetadataPatch{
		TerraformType:     labelsTerraformType,
		AttributeName:     "labels",
		AllowEmptyPattern: labelsAllowEmptyPattern,
	}

	if err := service.initResources(client, metadataPatchTestAPIResources()); err != nil {
		t.Fatalf("initResources() error = %v", err)
	}

	if len(service.Resources) != 2 {
		t.Fatalf("Resources len = %d, want 2", len(service.Resources))
	}
	resources := resourcesByID(service.Resources)
	resource := resources["apiVersion=v1,kind=ConfigMap,namespace=default,name=app-config"]
	if resource.InstanceInfo.Type != labelsTerraformType {
		t.Fatalf("resource type = %q, want %q", resource.InstanceInfo.Type, labelsTerraformType)
	}
	if resource.ResourceName != "tfer--labels-002F-v1-002F-ConfigMap-002F-default-002F-app-config" {
		t.Fatalf("resource name = %q, want ConfigMap labels resource name", resource.ResourceName)
	}
	for key, want := range map[string]string{
		"id":                   "apiVersion=v1,kind=ConfigMap,namespace=default,name=app-config",
		"api_version":          "v1",
		"kind":                 "ConfigMap",
		"metadata.#":           "1",
		"metadata.0.name":      "app-config",
		"metadata.0.namespace": "default",
		"labels.%":             "2",
		"labels.app":           "demo",
		"labels.empty":         "",
	} {
		if got := resource.InstanceState.Attributes[key]; got != want {
			t.Fatalf("attribute %q = %q, want %q", key, got, want)
		}
	}
	if len(resource.AllowEmptyValues) != 1 || resource.AllowEmptyValues[0] != labelsAllowEmptyPattern {
		t.Fatalf("AllowEmptyValues = %#v, want %#v", resource.AllowEmptyValues, []string{labelsAllowEmptyPattern})
	}
	if _, err := tfcompat.HCL2ValueFromFlatmap(resource.InstanceState.Attributes, metadataPatchTestBlock("labels", true).ImpliedType()); err != nil {
		t.Fatalf("labels flatmap does not decode into provider schema: %v", err)
	}

	namespaceResource := resources["apiVersion=v1,kind=Namespace,name=team-a"]
	if _, ok := namespaceResource.InstanceState.Attributes["metadata.0.namespace"]; ok {
		t.Fatal("cluster-scoped metadata resource included namespace attribute")
	}
}

func TestMetadataPatchInitResourcesAnnotations(t *testing.T) {
	configMap := newUnstructured("v1", "ConfigMap", "app-config", "default")
	configMap.SetAnnotations(map[string]string{
		"example.com/owner": "platform",
	})
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			{Version: "v1", Resource: "configmaps"}: "ConfigMapList",
			{Version: "v1", Resource: "namespaces"}: "NamespaceList",
		},
		configMap,
	)
	service := &MetadataPatch{
		TerraformType:     annotationsTerraformType,
		AttributeName:     "annotations",
		AllowEmptyPattern: annotationsAllowEmptyPattern,
	}

	if err := service.initResources(client, metadataPatchTestAPIResources()); err != nil {
		t.Fatalf("initResources() error = %v", err)
	}

	if len(service.Resources) != 1 {
		t.Fatalf("Resources len = %d, want 1", len(service.Resources))
	}
	resource := service.Resources[0]
	for key, want := range map[string]string{
		"id":                            "apiVersion=v1,kind=ConfigMap,namespace=default,name=app-config",
		"api_version":                   "v1",
		"kind":                          "ConfigMap",
		"metadata.#":                    "1",
		"metadata.0.name":               "app-config",
		"metadata.0.namespace":          "default",
		"annotations.%":                 "1",
		"annotations.example.com/owner": "platform",
	} {
		if got := resource.InstanceState.Attributes[key]; got != want {
			t.Fatalf("attribute %q = %q, want %q", key, got, want)
		}
	}
	if _, err := tfcompat.HCL2ValueFromFlatmap(resource.InstanceState.Attributes, metadataPatchTestBlock("annotations", false).ImpliedType()); err != nil {
		t.Fatalf("annotations flatmap does not decode into provider schema: %v", err)
	}
}

func TestKubernetesPreferredResourcesKeepsPartialDiscoveryResults(t *testing.T) {
	lists := metadataPatchTestAPIResources()
	got, err := kubernetesPreferredResources(metadataPatchDiscoveryClient{
		lists: lists,
		err: &discovery.ErrGroupDiscoveryFailed{Groups: map[schema.GroupVersion]error{
			{Group: "broken.example.com", Version: "v1"}: errors.New("unavailable"),
		}},
	})
	if err != nil {
		t.Fatalf("kubernetesPreferredResources() error = %v", err)
	}
	if len(got.lists) != len(lists) || len(got.unread) != 1 {
		t.Fatalf("got %d lists and %v, want %d lists and one unread group", len(got.lists), got.unread, len(lists))
	}
}

// An aggregated API that does not answer can hold labels, annotations and
// environment variables.
func TestUnreadGroupsReachTheReport(t *testing.T) {
	clients := &clusterClients{preferred: func() (clusterAPIs, error) {
		return clusterAPIs{unread: []schema.GroupVersion{{Group: "a.example.com", Version: "v1"}, {Group: "b.example.com", Version: "v1"}}}, nil
	}}
	for filter, want := range map[string]int{
		"": 2,
		"Type=labels;Name=id;Value='apiVersion=b.example.com/v1,kind=Thing,name=x'": 1,
		"Type=labels;Name=id;Value='apiVersion=v1,kind=ConfigMap,name=x'":           0,
	} {
		service := &MetadataPatch{TerraformType: labelsTerraformType, AttributeName: "labels"}
		service.clients = clients
		if filter != "" {
			if err := service.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		skips := &importreport.Skips{}
		service.CollectSkips(skips)
		if err := service.InitResources(); err != nil {
			t.Fatal(err)
		}
		lists := 0
		for _, skip := range skips.All() {
			lists += skip.Lists
			if skip.Reason != importreport.ReasonIncompleteDiscovery || skip.Type != labelsTerraformType {
				t.Errorf("%q: %+v", filter, skip)
			}
		}
		if lists != want {
			t.Errorf("%q: %d unread lists, want %d", filter, lists, want)
		}
	}
	env := &Env{}
	env.clients = clients
	skips := &importreport.Skips{}
	env.CollectSkips(skips)
	if err := env.InitResources(); err != nil || len(skips.All()) != 1 {
		t.Errorf("env: %v, %v", skips.All(), err)
	}

	p := &KubernetesProvider{}
	p.sessionCatalog().loadClients = func() (*clusterClients, error) { return clients, nil }
	p.sessionCatalog().openWrapper = func(bool) (schemaWrapper, error) { return &catalogWrapper{}, nil }
	if got := p.UnreadCatalog(); got != 2 {
		t.Errorf("the catalog lacks %d groups, want 2", got)
	}
}

func TestKubernetesPreferredResourcesReturnsNonPartialDiscoveryErrors(t *testing.T) {
	if _, err := kubernetesPreferredResources(metadataPatchDiscoveryClient{err: errors.New("boom")}); err == nil {
		t.Fatal("kubernetesPreferredResources() error = nil, want error")
	}
}

func TestMetadataPatchInitResourcesSkipsInitiallyForbiddenKind(t *testing.T) {
	configMap := newUnstructured("v1", "ConfigMap", "app-config", "default")
	configMap.SetLabels(map[string]string{"app": "demo"})
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			{Version: "v1", Resource: "configmaps"}: "ConfigMapList",
			{Version: "v1", Resource: "secrets"}:    "SecretList",
		},
		configMap,
	)
	client.PrependReactor("list", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "", nil)
	})
	service := &MetadataPatch{
		TerraformType:     labelsTerraformType,
		AttributeName:     "labels",
		AllowEmptyPattern: labelsAllowEmptyPattern,
	}
	skips := &importreport.Skips{}
	service.CollectSkips(skips)

	if err := service.initResources(client, []*metav1.APIResourceList{{
		GroupVersion: "v1",
		APIResources: []metav1.APIResource{
			{Name: "configmaps", Kind: "ConfigMap", Namespaced: true, Verbs: []string{"get", "list", "patch"}},
			{Name: "secrets", Kind: "Secret", Namespaced: true, Verbs: []string{"get", "list", "patch"}},
		},
	}}); err != nil {
		t.Fatalf("initResources() error = %v", err)
	}

	if got := skips.All(); len(got) != 1 || got[0] != (importreport.Skip{Reason: importreport.ReasonPermission, Type: labelsTerraformType, Lists: 1}) {
		t.Errorf("counted %v, want one denied list", got)
	}
	assertResourceIDs(t, service.Resources, []string{"apiVersion=v1,kind=ConfigMap,namespace=default,name=app-config"})
}

func TestMetadataPatchSupportsResourceRequiresReadAndPatchVerbs(t *testing.T) {
	tests := []struct {
		name     string
		resource metav1.APIResource
		want     bool
	}{
		{
			name:     "manageable resource",
			resource: metav1.APIResource{Name: "configmaps", Kind: "ConfigMap", Verbs: []string{"get", "list", "patch"}},
			want:     true,
		},
		{
			name:     "list only",
			resource: metav1.APIResource{Name: "widgets", Kind: "Widget", Verbs: []string{"list"}},
		},
		{
			name:     "missing patch",
			resource: metav1.APIResource{Name: "widgets", Kind: "Widget", Verbs: []string{"get", "list"}},
		},
		{
			name:     "missing get",
			resource: metav1.APIResource{Name: "widgets", Kind: "Widget", Verbs: []string{"list", "patch"}},
		},
		{
			name:     "subresource",
			resource: metav1.APIResource{Name: "configmaps/status", Kind: "ConfigMap", Verbs: []string{"get", "list", "patch"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := metadataPatchSupportsResource(tt.resource); got != tt.want {
				t.Fatalf("metadataPatchSupportsResource() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestAddMetadataPatchServices(t *testing.T) {
	resources := serviceFactories{}

	addMetadataPatchServices(resources, func(name string) bool {
		return name == labelsTerraformType || name == annotationsTerraformType
	})

	for name, want := range map[string]string{labelsServiceName: labelsTerraformType, annotationsServiceName: annotationsTerraformType} {
		create, ok := resources[name]
		if !ok {
			t.Fatalf("missing %s service", name)
		}
		if service, ok := create(KubernetesService{}).(*MetadataPatch); !ok || service.TerraformType != want {
			t.Fatalf("%s service = %#v, want MetadataPatch with %q", name, service, want)
		}
	}
}

func TestAddMetadataPatchServicesRequiresProviderTypes(t *testing.T) {
	resources := serviceFactories{}

	addMetadataPatchServices(resources, func(string) bool {
		return false
	})

	if len(resources) != 0 {
		t.Fatalf("resources len = %d, want 0", len(resources))
	}
}

func TestPostProcessImportResourcesRemovesOverlappingMetadataPatches(t *testing.T) {
	provider := KubernetesProvider{}
	fullConfigMap := terraformutils.NewSimpleResource(
		"default/app-config",
		"default/app-config",
		"kubernetes_config_map_v1",
		"kubernetes",
		nil,
	)
	resourcesByService := map[string][]terraformutils.Resource{
		"configmaps": {fullConfigMap},
		labelsServiceName: {
			metadataPatchTestResource(labelsTerraformType, "apiVersion=v1,kind=ConfigMap,namespace=default,name=app-config"),
			metadataPatchTestResource(labelsTerraformType, "apiVersion=v1,kind=ConfigMap,namespace=default,name=other-config"),
		},
		annotationsServiceName: {
			metadataPatchTestResource(annotationsTerraformType, "apiVersion=v1,kind=ConfigMap,namespace=default,name=app-config"),
			metadataPatchTestResource(annotationsTerraformType, "apiVersion=v1,kind=ConfigMap,namespace=default,name=other-config"),
		},
	}

	got := provider.PostProcessImportResources(resourcesByService)

	assertResourceIDs(t, got[labelsServiceName], []string{"apiVersion=v1,kind=ConfigMap,namespace=default,name=other-config"})
	assertResourceIDs(t, got[annotationsServiceName], []string{"apiVersion=v1,kind=ConfigMap,namespace=default,name=other-config"})
}

func TestPostProcessImportResourcesRemovesFallbackNativeMetadataPatchOverlap(t *testing.T) {
	provider := KubernetesProvider{}
	fullWidget := terraformutils.NewSimpleResource(
		"default/sample",
		"default/sample",
		"kubernetes_widget",
		"kubernetes",
		nil,
	)
	resourcesByService := map[string][]terraformutils.Resource{
		"widgets": {fullWidget},
		labelsServiceName: {
			metadataPatchTestResource(labelsTerraformType, "apiVersion=example.com/v1,kind=Widget,namespace=default,name=sample"),
			metadataPatchTestResource(labelsTerraformType, "apiVersion=example.com/v1,kind=Widget,namespace=default,name=other"),
			metadataPatchTestResource(labelsTerraformType, "apiVersion=example.com/v1,kind=Gadget,namespace=default,name=sample"),
		},
	}

	got := provider.PostProcessImportResources(resourcesByService)

	assertResourceIDs(t, got[labelsServiceName], []string{
		"apiVersion=example.com/v1,kind=Widget,namespace=default,name=other",
		"apiVersion=example.com/v1,kind=Gadget,namespace=default,name=sample",
	})
}

func TestPostProcessImportResourcesKeepsAmbiguousFallbackNativeMetadataPatchOverlap(t *testing.T) {
	provider := KubernetesProvider{}
	fullWidget := terraformutils.NewSimpleResource(
		"default/sample",
		"default/sample",
		"kubernetes_widget",
		"kubernetes",
		nil,
	)
	resourcesByService := map[string][]terraformutils.Resource{
		"widgets": {fullWidget},
		labelsServiceName: {
			metadataPatchTestResource(labelsTerraformType, "apiVersion=example.com/v1,kind=Widget,namespace=default,name=sample"),
			metadataPatchTestResource(labelsTerraformType, "apiVersion=other.example.com/v1,kind=Widget,namespace=default,name=sample"),
		},
	}

	got := provider.PostProcessImportResources(resourcesByService)

	assertResourceIDs(t, got[labelsServiceName], []string{
		"apiVersion=example.com/v1,kind=Widget,namespace=default,name=sample",
		"apiVersion=other.example.com/v1,kind=Widget,namespace=default,name=sample",
	})
}

func TestPostProcessImportResourcesRemovesManifestMetadataPatchOverlap(t *testing.T) {
	provider := KubernetesProvider{}
	manifest := terraformutils.NewSimpleResource(
		"apiVersion=example.com/v1,kind=Widget,namespace=default,name=sample",
		"example.com/v1/Widget/default/sample",
		manifestTerraformResourceName,
		"kubernetes",
		nil,
	)
	resourcesByService := map[string][]terraformutils.Resource{
		"example.com/v1/widgets": {manifest},
		labelsServiceName: {
			metadataPatchTestResource(labelsTerraformType, "apiVersion=example.com/v1,kind=Widget,namespace=default,name=sample"),
		},
	}

	got := provider.PostProcessImportResources(resourcesByService)

	if _, ok := got[labelsServiceName]; ok {
		t.Fatalf("resources[%q] was not removed after manifest overlap", labelsServiceName)
	}
}

func TestPostProcessImportResourcesRemovesClusterScopedNativeMetadataPatchOverlap(t *testing.T) {
	provider := KubernetesProvider{}
	namespace := terraformutils.NewSimpleResource(
		"team-a",
		"team-a",
		"kubernetes_namespace_v1",
		"kubernetes",
		nil,
	)
	resourcesByService := map[string][]terraformutils.Resource{
		"namespaces": {namespace},
		labelsServiceName: {
			metadataPatchTestResource(labelsTerraformType, "apiVersion=v1,kind=Namespace,name=team-a"),
		},
	}

	got := provider.PostProcessImportResources(resourcesByService)

	if _, ok := got[labelsServiceName]; ok {
		t.Fatalf("resources[%q] was not removed after cluster-scoped native overlap", labelsServiceName)
	}
}

func TestPostProcessImportResourcesRemovesClusterScopedManifestMetadataPatchOverlap(t *testing.T) {
	provider := KubernetesProvider{}
	manifest := terraformutils.NewSimpleResource(
		"apiVersion=example.com/v1,kind=Widget,name=sample",
		"example.com/v1/Widget/sample",
		manifestTerraformResourceName,
		"kubernetes",
		nil,
	)
	resourcesByService := map[string][]terraformutils.Resource{
		"example.com/v1/widgets": {manifest},
		labelsServiceName: {
			metadataPatchTestResource(labelsTerraformType, "apiVersion=example.com/v1,kind=Widget,name=sample"),
		},
	}

	got := provider.PostProcessImportResources(resourcesByService)

	if _, ok := got[labelsServiceName]; ok {
		t.Fatalf("resources[%q] was not removed after cluster-scoped manifest overlap", labelsServiceName)
	}
}

func metadataPatchTestAPIResources() []*metav1.APIResourceList {
	return []*metav1.APIResourceList{{
		GroupVersion: "v1",
		APIResources: []metav1.APIResource{
			{Name: "configmaps", Kind: "ConfigMap", Namespaced: true, Verbs: []string{"get", "list", "patch"}},
			{Name: "configmaps/status", Kind: "ConfigMap", Namespaced: true, Verbs: []string{"get", "list"}},
			{Name: "secrets", Kind: "Secret", Namespaced: true, Verbs: []string{"get"}},
			{Name: "namespaces", Kind: "Namespace", Verbs: []string{"get", "list", "patch"}},
		},
	}}
}

type metadataPatchDiscoveryClient struct {
	discovery.DiscoveryInterface
	lists []*metav1.APIResourceList
	err   error
}

func (m metadataPatchDiscoveryClient) ServerPreferredResources() ([]*metav1.APIResourceList, error) {
	return m.lists, m.err
}

func metadataPatchTestBlock(attributeName string, required bool) *configschema.Block {
	metadataAttribute := &configschema.Attribute{
		Type: cty.Map(cty.String),
	}
	if required {
		metadataAttribute.Required = true
	} else {
		metadataAttribute.Optional = true
	}

	return &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"id": {
				Type:     cty.String,
				Computed: true,
			},
			"api_version": {
				Type:     cty.String,
				Required: true,
			},
			"kind": {
				Type:     cty.String,
				Required: true,
			},
			attributeName: metadataAttribute,
			"field_manager": {
				Type:     cty.String,
				Optional: true,
			},
			"force": {
				Type:     cty.Bool,
				Optional: true,
			},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"metadata": {
				Nesting:  configschema.NestingList,
				MinItems: 1,
				MaxItems: 1,
				Block: configschema.Block{
					Attributes: map[string]*configschema.Attribute{
						"name": {
							Type:     cty.String,
							Required: true,
						},
						"namespace": {
							Type:     cty.String,
							Optional: true,
						},
					},
				},
			},
		},
	}
}

func resourcesByID(resources []terraformutils.Resource) map[string]terraformutils.Resource {
	byID := map[string]terraformutils.Resource{}
	for _, resource := range resources {
		byID[resource.InstanceState.ID] = resource
	}
	return byID
}

func metadataPatchTestResource(resourceType, id string) terraformutils.Resource {
	return terraformutils.NewResource(
		id,
		id,
		resourceType,
		"kubernetes",
		map[string]string{"id": id},
		nil,
		nil,
	)
}
