// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"
)

func TestNewResource(t *testing.T) {
	r := NewResource("vpc-123", "my-vpc", "aws_vpc", "aws",
		map[string]string{"cidr": "10.0.0.0/16"},
		[]string{"tags."},
		map[string]interface{}{"extra": "field"},
	)

	if r.InstanceState.ID != "vpc-123" {
		t.Errorf("ID = %q, want %q", r.InstanceState.ID, "vpc-123")
	}
	if r.InstanceInfo.Type != "aws_vpc" {
		t.Errorf("Type = %q, want %q", r.InstanceInfo.Type, "aws_vpc")
	}
	wantName := TfSanitize("my-vpc")
	if r.ResourceName != wantName {
		t.Errorf("ResourceName = %q, want %q", r.ResourceName, wantName)
	}
	if r.Provider != "aws" {
		t.Errorf("Provider = %q, want %q", r.Provider, "aws")
	}
	wantID := "aws_vpc." + wantName
	if r.InstanceInfo.Id != wantID {
		t.Errorf("InstanceInfo.Id = %q, want %q", r.InstanceInfo.Id, wantID)
	}
}

func TestNewResourceSanitizesName(t *testing.T) {
	r := NewResource("id", "my resource/name", "aws_vpc", "aws", nil, nil, nil)
	if r.ResourceName != TfSanitize("my resource/name") {
		t.Errorf("ResourceName = %q, want sanitized form", r.ResourceName)
	}
}

func TestNewSimpleResource(t *testing.T) {
	r := NewSimpleResource("id-1", "name-1", "aws_s3_bucket", "aws", []string{"tags."})
	if r.InstanceState.ID != "id-1" {
		t.Errorf("ID = %q, want %q", r.InstanceState.ID, "id-1")
	}
	if len(r.AllowEmptyValues) != 1 || r.AllowEmptyValues[0] != "tags." {
		t.Errorf("AllowEmptyValues = %v, want [tags.]", r.AllowEmptyValues)
	}
}

func TestGetIDKeyDefault(t *testing.T) {
	r := Resource{
		InstanceState: &tfcompat.InstanceState{
			Attributes: map[string]string{"name": "test"},
		},
	}
	if got := r.GetIDKey(); got != "id" {
		t.Errorf("GetIDKey() = %q, want %q", got, "id")
	}
}

func TestGetIDKeySelfLink(t *testing.T) {
	r := Resource{
		InstanceState: &tfcompat.InstanceState{
			Attributes: map[string]string{"self_link": "https://..."},
		},
	}
	if got := r.GetIDKey(); got != "self_link" {
		t.Errorf("GetIDKey() = %q, want %q", got, "self_link")
	}
}

func TestServiceName(t *testing.T) {
	tests := []struct {
		resourceType string
		provider     string
		want         string
	}{
		{"aws_vpc", "aws", "vpc"},
		{"google_compute_instance", "google", "compute_instance"},
		{"azurerm_resource_group", "azurerm", "resource_group"},
	}

	for _, tc := range tests {
		r := Resource{
			Provider:     tc.provider,
			InstanceInfo: &tfcompat.InstanceInfo{Type: tc.resourceType},
		}
		if got := r.ServiceName(); got != tc.want {
			t.Errorf("ServiceName() for %q = %q, want %q", tc.resourceType, got, tc.want)
		}
	}
}

func TestResourceFilterIsApplicable(t *testing.T) {
	tests := []struct {
		name        string
		filterSvc   string
		serviceName string
		want        bool
	}{
		{"empty filter matches all", "", "any_service", true},
		{"matching service", "vpc", "vpc", true},
		{"non-matching service", "vpc", "subnet", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rf := &ResourceFilter{ServiceName: tc.filterSvc}
			if got := rf.IsApplicable(tc.serviceName); got != tc.want {
				t.Errorf("IsApplicable(%q) = %v, want %v", tc.serviceName, got, tc.want)
			}
		})
	}
}

func TestResourceFilterIsInitial(t *testing.T) {
	rf := &ResourceFilter{FieldPath: "id"}
	if !rf.isInitial() {
		t.Error("isInitial() = false for FieldPath=id")
	}

	rf2 := &ResourceFilter{FieldPath: "name"}
	if rf2.isInitial() {
		t.Error("isInitial() = true for FieldPath=name")
	}
}

func TestResourceFilterByID(t *testing.T) {
	r := Resource{
		Provider: "aws",
		InstanceInfo: &tfcompat.InstanceInfo{
			Type: "aws_vpc",
		},
		InstanceState: &tfcompat.InstanceState{
			ID: "vpc-123",
		},
	}

	rf := &ResourceFilter{
		FieldPath:        "id",
		AcceptableValues: []string{"vpc-123"},
	}
	if !rf.Filter(r) {
		t.Error("Filter should accept resource with matching ID")
	}

	rf2 := &ResourceFilter{
		FieldPath:        "id",
		AcceptableValues: []string{"vpc-999"},
	}
	if rf2.Filter(r) {
		t.Error("Filter should reject resource with non-matching ID")
	}
}

func TestTypedAttributesAsMapFiltersIgnoredTopLevelAttributes(t *testing.T) {
	raw := json.RawMessage(`{
		"id": "apiVersion=example.com/v1,kind=Widget,name=sample",
		"manifest": {
			"apiVersion": "example.com/v1",
			"kind": "Widget"
		},
		"object": {
			"computed": true
		}
	}`)
	attributes, err := typedAttributesAsMap(raw, []*regexp.Regexp{
		regexp.MustCompile("^id$"),
		regexp.MustCompile("^object$"),
	})
	if err != nil {
		t.Fatalf("typedAttributesAsMap() error = %v", err)
	}
	if _, ok := attributes["id"]; ok {
		t.Fatal("id attribute was not filtered")
	}
	if _, ok := attributes["object"]; ok {
		t.Fatal("object attribute was not filtered")
	}
	manifest, ok := attributes["manifest"].(map[string]interface{})
	if !ok {
		t.Fatalf("manifest attribute type = %T, want map[string]interface{}", attributes["manifest"])
	}
	if manifest["apiVersion"] != "example.com/v1" {
		t.Fatalf("manifest.apiVersion = %v, want %q", manifest["apiVersion"], "example.com/v1")
	}
}

func TestObjectArgumentSurvivesCompactReplay(t *testing.T) {
	schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{
		"cloudflare_zone": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"account": {Required: true, NestedType: &configschema.Object{Nesting: configschema.NestingSingle,
				Attributes: map[string]*configschema.Attribute{"id": {Required: true, Type: cty.String}}}},
		}}},
	}}
	r := NewSimpleResource("zone", "example", "cloudflare_zone", "cloudflare", nil)
	r.InstanceState.Attributes["account.id"] = "owner"
	if err := newConversion(schema).convert(&r); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var saved Resource
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	other := NewSimpleResource("other", "example", "example_block", "example", nil)
	other.Item = map[string]any{"account": map[string]any{"id": "other"}}
	hcl, err := HclPrintResource([]Resource{saved, other}, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hcl), "account = {") || !strings.Contains(string(hcl), "account {") || !strings.Contains(string(hcl), `"owner"`) {
		t.Fatalf("expected an argument and a distinct block:\n%s", hcl)
	}
}

func TestConvertTFstateUsesTypedManifestWhenFlatmapHasNoManifest(t *testing.T) {
	resource := Resource{
		InstanceInfo: &tfcompat.InstanceInfo{Type: "kubernetes_manifest"},
		InstanceState: &tfcompat.InstanceState{
			Attributes: map[string]string{
				"id": "apiVersion=example.com/v1,kind=Widget,name=sample",
			},
			TypedAttributes: json.RawMessage("{\"id\":\"apiVersion=example.com/v1,kind=Widget,name=sample\",\"manifest\":{},\"object\":{\"apiVersion\":\"example.com/v1\",\"kind\":\"Widget\",\"metadata\":{\"name\":\"sample\",\"uid\":\"uid-123\",\"resourceVersion\":\"123\",\"managedFields\":[{\"manager\":\"controller\"}]},\"spec\":{\"bigInteger\":9007199254740993},\"status\":{\"phase\":\"Ready\"}},\"field_manager\":null,\"timeouts\":null,\"wait\":null}"),
		},
		IgnoreKeys: []string{"^id$"},
	}

	if err := newConversion(kubernetesManifestTestSchema()).convert(&resource); err != nil {
		t.Fatalf("ConvertTFstate() error = %v", err)
	}

	manifest, ok := resource.Item["manifest"].(map[string]interface{})
	if !ok {
		t.Fatalf("manifest attribute type = %T, want map[string]interface{}", resource.Item["manifest"])
	}
	if manifest["apiVersion"] != "example.com/v1" {
		t.Fatalf("manifest.apiVersion = %v, want %q", manifest["apiVersion"], "example.com/v1")
	}
	metadata := manifest["metadata"].(map[string]interface{})
	if metadata["name"] != "sample" {
		t.Fatalf("manifest.metadata.name = %v, want %q", metadata["name"], "sample")
	}
	for _, key := range []string{"uid", "resourceVersion", "managedFields"} {
		if _, ok := metadata[key]; ok {
			t.Fatalf("manifest.metadata.%s was not stripped", key)
		}
	}
	if _, ok := manifest["status"]; ok {
		t.Fatal("manifest.status was not stripped")
	}
	spec := manifest["spec"].(map[string]interface{})
	assertJSONNumber(t, spec["bigInteger"], "9007199254740993")
	if _, ok := resource.Item["id"]; ok {
		t.Fatal("id attribute was not filtered from typed manifest fallback")
	}
	if _, ok := resource.Item["object"]; ok {
		t.Fatal("object attribute was not filtered from generated config item")
	}
	for _, key := range []string{"field_manager", "timeouts", "wait"} {
		if _, ok := resource.Item[key]; ok {
			t.Fatalf("%s null block attribute was not filtered from generated config item", key)
		}
	}
}

func assertJSONNumber(t *testing.T, value interface{}, want string) {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		t.Fatalf("number type = %T, want json.Number", value)
	}
	if number.String() != want {
		t.Fatalf("number = %s, want %s", number.String(), want)
	}
}

func TestConvertTFstateKeepsParsedManifestWhenFlatmapHasManifest(t *testing.T) {
	resource := Resource{
		InstanceInfo: &tfcompat.InstanceInfo{Type: "kubernetes_manifest"},
		InstanceState: &tfcompat.InstanceState{
			Attributes: map[string]string{
				"manifest.%":          "2",
				"manifest.apiVersion": "example.com/v1",
				"manifest.kind":       "Widget",
			},
			TypedAttributes: json.RawMessage("{\"manifest\":{\"apiVersion\":\"typed.example.com/v1\",\"kind\":\"Widget\"}}"),
		},
	}

	if err := newConversion(kubernetesManifestTestSchema()).convert(&resource); err != nil {
		t.Fatalf("ConvertTFstate() error = %v", err)
	}

	manifest := resource.Item["manifest"].(map[string]interface{})
	if manifest["apiVersion"] != "example.com/v1" {
		t.Fatalf("manifest.apiVersion = %v, want flatmap value %q", manifest["apiVersion"], "example.com/v1")
	}
}

func BenchmarkConvertResources(b *testing.B) {
	pass := newConversion(kubernetesManifestTestSchema())
	r := NewSimpleResource("example", "example", "kubernetes_manifest", "kubernetes", []string{"^manifest.key$"})
	r.InstanceState.Attributes = map[string]string{"id": "example", "manifest.%": "1", "manifest.key": "value"}
	r.IgnoreKeys = []string{"^id$", "^status$", `^endpoint\.(.*)`}
	b.ReportAllocs()
	for b.Loop() {
		if err := pass.convert(&r); err != nil {
			b.Fatal(err)
		}
	}
}

func TestMissingResourceSchemaReturnsError(t *testing.T) {
	r := NewSimpleResource("example", "example", "unavailable", "demo", nil)
	if err := newConversion(kubernetesManifestTestSchema()).convert(&r); err == nil {
		t.Fatal("missing resource schema accepted")
	}
}

func TestConversionRespectsPerResourceRules(t *testing.T) {
	pass := newConversion(kubernetesManifestTestSchema())
	r := NewSimpleResource("example", "example", "kubernetes_manifest", "kubernetes", nil)
	r.InstanceState.Attributes = map[string]string{"id": "example", "manifest.%": "1", "manifest.key": "value"}
	r.IgnoreKeys = []string{"^id$"}
	if err := pass.convert(&r); err != nil || r.Item["id"] != nil {
		t.Fatalf("ignored id: %v, %v", r.Item, err)
	}
	r.IgnoreKeys = nil
	if err := pass.convert(&r); err != nil || r.Item["id"] != "example" {
		t.Fatalf("retained id: %v, %v", r.Item, err)
	}
	r.AllowEmptyValues = []string{"["}
	if err := pass.convert(&r); err == nil {
		t.Fatal("expected an invalid pattern error")
	}
}

func kubernetesManifestTestSchema() *providerproto.GetProviderSchemaResponse {
	return &providerproto.GetProviderSchemaResponse{
		ResourceTypes: map[string]configschema.Schema{
			"kubernetes_manifest": {
				Block: &configschema.Block{
					Attributes: map[string]*configschema.Attribute{
						"id": {
							Type:     cty.String,
							Computed: true,
						},
						"manifest": {
							Type:     cty.Map(cty.String),
							Optional: true,
						},
					},
				},
			},
		},
	}
}
