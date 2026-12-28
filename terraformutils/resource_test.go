// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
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
			"value": {"apiVersion": "example.com/v1", "kind": "Widget"},
			"type": ["object", {"apiVersion": "string", "kind": "string"}]
		},
		"object": {"value": {"computed": true}, "type": ["object", {"computed": "bool"}]}
	}`)
	attributes, err := typedAttributesAsMap(raw, manifestSchema().ResourceTypes["kubernetes_manifest"].Block.ImpliedType(), []*regexp.Regexp{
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

func TestSetOrderAndProviderMetadataAcrossDiscovery(t *testing.T) {
	var previousState, previousHCL []byte
	for _, order := range [][]string{{"beta", "alpha"}, {"alpha", "beta"}} {
		var rows []Resource
		for _, id := range order {
			var members []cty.Value
			for i := range 12 {
				n := i
				if order[0] == "beta" {
					n = 11 - i
				}
				members = append(members, cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal(id + strconv.Itoa(n))}))
			}
			input := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal(id), "rules": cty.SetVal(members)})
			r := NewSimpleResource(id, id, "example_item", "example", nil)
			r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(input, input.Type(), 1)
			r.InstanceState.Private = []byte("opaque-" + id)
			r.InstanceState.Identity = &tfcompat.ResourceIdentity{Version: 2, Data: ctyjson.SimpleJSONValue{
				Value: cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal(id)}),
			}}
			if err := r.ParseTFstate(NewFlatmapParser(r.InstanceState.Attributes, []*regexp.Regexp{regexp.MustCompile("^id$")}, nil), input.Type()); err != nil {
				t.Fatal(err)
			}
			rules, err := json.Marshal(r.Item["rules"])
			if err != nil {
				t.Fatal(err)
			}
			want, err := ctyjson.Marshal(input.GetAttr("rules"), input.GetAttr("rules").Type())
			if err != nil || !bytes.Equal(rules, want) {
				t.Errorf("set lost provider order: got %s, want %s (%v)", rules, want, err)
			}
			rows = append(rows, r)
		}
		state, err := PrintTfState(rows)
		if err != nil {
			t.Fatal(err)
		}
		config, err := HclPrintResource(rows, nil, "hcl", true)
		if err != nil {
			t.Fatal(err)
		}
		if previousState != nil && (!bytes.Equal(state, previousState) || !bytes.Equal(config, previousHCL)) {
			t.Error("reordered discovery changed generated state or configuration")
		}
		previousState, previousHCL = state, config
		var decoded TfStateV4
		if err := json.Unmarshal(state, &decoded); err != nil {
			t.Fatal(err)
		}
		for _, row := range decoded.Resources {
			inst := row.Instances[0]
			id := strings.TrimPrefix(row.Name, "tfer--")
			if string(inst.Private) != "opaque-"+id || inst.IdentitySchemaVersion == nil || *inst.IdentitySchemaVersion != 2 ||
				inst.Identity == nil || inst.Identity.Value.GetAttr("name").AsString() != id {
				t.Fatalf("state lost provider metadata for %s", row.Name)
			}
		}
		plan, err := json.Marshal(rows)
		if err != nil || bytes.Contains(plan, []byte(`"Private"`)) || bytes.Contains(plan, []byte(`"Identity"`)) || bytes.Contains(config, []byte("opaque-")) {
			t.Fatalf("provider metadata escaped into editable output: %v", err)
		}
	}
}

func TestNestedObjectArgumentsAndSparseLists(t *testing.T) {
	rule := cty.Object(map[string]cty.Type{"name": cty.String})
	block := &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"rules":   {Type: cty.Set(rule), Required: true},
			"names":   {Type: cty.List(cty.String), Required: true},
			"headers": {Type: cty.List(cty.Map(cty.String)), Optional: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"scope": {Nesting: configschema.NestingList, Block: configschema.Block{
				Attributes: map[string]*configschema.Attribute{"rules": {Type: cty.List(rule), Optional: true}},
			}},
		},
	}
	schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"demo": {Block: block}}}
	r := NewResource("example", "one", "demo", "demo", map[string]string{
		"rules.#": "1", "rules.0.name": "outer",
		"names.#": "4", "names.0": "first", "names.2": "", "names.3": "last",
		"scope.#": "1", "scope.0.rules.#": "1", "scope.0.rules.0.name": "inner",
		"headers.#": "1", "headers.0.%": "1", "headers.0.x.demo": "literal",
	}, nil, nil)
	if err := newConversion(schema, "").convert(&r); err != nil {
		t.Fatal(err)
	}
	raw, err := HclPrintResource([]Resource{r}, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	file, diags := hclsyntax.ParseConfig(raw, "demo.tf", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatal(diags.Error())
	}
	body := file.Body.(*hclsyntax.Body).Blocks[0].Body
	if body.Attributes["rules"] == nil || body.Attributes["headers"] == nil ||
		len(body.Blocks) != 1 || body.Blocks[0].Type != "scope" || body.Blocks[0].Body.Attributes["rules"] == nil {
		t.Errorf("expected object arguments within the resource and its scope block:\n%s", raw)
	}
	names, diags := body.Attributes["names"].Expr.Value(nil)
	want := cty.TupleVal([]cty.Value{cty.StringVal("first"), cty.NullVal(cty.DynamicPseudoType), cty.StringVal(""), cty.StringVal("last")})
	if diags.HasErrors() || !names.RawEquals(want) {
		t.Errorf("list positions changed: %#v, %v", names, diags)
	}
}

func TestMapComputedFieldsRespectElementBoundaries(t *testing.T) {
	block := &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"dynamic": {Type: cty.DynamicPseudoType, Optional: true},
			"items": {Optional: true, NestedType: &configschema.Object{
				Nesting: configschema.NestingMap, Attributes: map[string]*configschema.Attribute{
					"status": {Type: cty.String, Computed: true},
					"config": {Type: cty.Map(cty.String), Optional: true},
				},
			}},
		},
	}
	pass := newConversion(&providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"demo": {Block: block}}}, "")
	for _, mode := range []string{"flatmap", "typed"} {
		t.Run(mode, func(t *testing.T) {
			values := map[string]cty.Value{}
			for _, key := range []string{"foo", "foo.bar"} {
				values[key] = cty.ObjectVal(map[string]cty.Value{
					"status": cty.StringVal("computed"),
					"config": cty.MapVal(map[string]cty.Value{"status": cty.StringVal("writable-" + key)}),
				})
			}
			fields := map[string]cty.Value{"items": cty.MapVal(values)}
			if mode == "typed" {
				fields["dynamic"] = cty.BoolVal(true) // Trigger typed fallback.
			}
			r := NewSimpleResource("one", "one", "demo", "demo", nil)
			r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(cty.ObjectVal(fields), pass.schema.ResourceType(block), 1)
			if err := pass.convert(&r); err != nil {
				t.Fatal(err)
			}
			items := r.Item["items"].(map[string]any)
			for key := range values {
				item := items[key].(map[string]any)
				config, _ := item["config"].(map[string]any)
				if _, ok := item["status"]; ok || config["status"] != "writable-"+key {
					t.Errorf("map field crossed element boundary for %q: %#v", key, item)
				}
			}
			if !bytes.Contains(r.InstanceState.TypedAttributes, []byte(`"status":"computed"`)) {
				t.Fatal("filter modified the provider snapshot")
			}
		})
	}
}

func TestTypedFallbackFiltersNestedAttributes(t *testing.T) {
	r := NewResource("one", "one", "demo", "demo", map[string]string{
		"dynamic.key": "value", "parts.#": "1", "parts.0.status": "internal", "parts.0.name": "keep",
	}, nil, nil)
	r.InstanceState.SetTypedAttributes(json.RawMessage(`{"dynamic":{"value":{"key":"value"},"type":["object",{"key":"string"}]},"parts":[{"status":"internal","name":"keep"}]}`))
	r.IgnoreKeys = []string{`^parts\.[0-9]+\.status$`}
	schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{
		"demo": {Block: &configschema.Block{
			Attributes: map[string]*configschema.Attribute{"dynamic": {Type: cty.DynamicPseudoType, Required: true}},
			BlockTypes: map[string]*configschema.NestedBlock{
				"parts": {Nesting: configschema.NestingList, Block: configschema.Block{
					Attributes: map[string]*configschema.Attribute{
						"status": {Type: cty.String, Computed: true},
						"name":   {Type: cty.String, Required: true},
					},
				}},
			},
		}},
	}}
	if err := newConversion(schema, "").convert(&r); err != nil {
		t.Fatal(err)
	}
	part := r.Item["parts"].([]any)[0].(map[string]any)
	if len(part) != 1 || part["name"] != "keep" || !bytes.Contains(r.InstanceState.TypedAttributes, []byte(`"status":"internal"`)) {
		t.Fatalf("typed fallback did not separate config and state: %#v", part)
	}
	raw, err := HclPrintResource([]Resource{r}, nil, "hcl", true)
	if err != nil || !bytes.Contains(raw, []byte("dynamic = {")) || !bytes.Contains(raw, []byte("parts {")) {
		t.Fatalf("typed fallback changed argument or block syntax:\n%s\n%v", raw, err)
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
	if err := newConversion(schema, "").convert(&r); err != nil {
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
			TypedAttributes: json.RawMessage("{\"id\":\"apiVersion=example.com/v1,kind=Widget,name=sample\",\"manifest\":{\"value\":{},\"type\":[\"object\",{}]},\"object\":{\"value\":{\"apiVersion\":\"example.com/v1\",\"kind\":\"Widget\",\"metadata\":{\"name\":\"sample\",\"uid\":\"uid-123\",\"resourceVersion\":\"123\",\"managedFields\":[{\"manager\":\"controller\"}]},\"spec\":{\"bigInteger\":9007199254740993},\"status\":{\"phase\":\"Ready\"}},\"type\":\"dynamic\"},\"field_manager\":null,\"timeouts\":[],\"wait\":[]}"),
		},
		IgnoreKeys: []string{"^id$"},
	}

	if err := newConversion(manifestSchema(), "").convert(&resource); err != nil {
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

	if err := newConversion(kubernetesManifestTestSchema(), "").convert(&resource); err != nil {
		t.Fatalf("ConvertTFstate() error = %v", err)
	}

	manifest := resource.Item["manifest"].(map[string]interface{})
	if manifest["apiVersion"] != "example.com/v1" {
		t.Fatalf("manifest.apiVersion = %v, want flatmap value %q", manifest["apiVersion"], "example.com/v1")
	}
}

func BenchmarkConvertResources(b *testing.B) {
	pass := newConversion(kubernetesManifestTestSchema(), "")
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
	if err := newConversion(kubernetesManifestTestSchema(), "").convert(&r); err == nil {
		t.Fatal("missing resource schema accepted")
	}
}

func TestConversionRespectsPerResourceRules(t *testing.T) {
	pass := newConversion(kubernetesManifestTestSchema(), "")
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

// An empty list of computed fields replaces the defaults of the provider, but an
// empty list of blocks means that there is none.
func TestManifestKeepsEmptyComputedFields(t *testing.T) {
	r := NewSimpleResource("one", "one", "kubernetes_manifest", "kubernetes", nil)
	r.InstanceState.TypedAttributes = json.RawMessage(`{"manifest":{"value":{"kind":"Widget"},"type":["object",{"kind":"string"}]},"object":null,"computed_fields":[],"wait":[]}`)
	if err := newConversion(manifestSchema(), "").convert(&r); err != nil {
		t.Fatal(err)
	}
	hcl, err := HclPrintResource([]Resource{r}, nil, "hcl", true)
	if err != nil || !strings.Contains(string(hcl), "computed_fields = []") || strings.Contains(string(hcl), "wait") {
		t.Errorf("unexpected configuration: %v\n%s", err, hcl)
	}
}

// The provider declares both objects without a type.
func manifestSchema() *providerproto.GetProviderSchemaResponse {
	return &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{
		"kubernetes_manifest": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"manifest": {Type: cty.DynamicPseudoType, Required: true},
			"object":   {Type: cty.DynamicPseudoType, Optional: true, Computed: true},

			"computed_fields": {Type: cty.List(cty.String), Optional: true},
		}, BlockTypes: map[string]*configschema.NestedBlock{
			"wait": {Nesting: configschema.NestingList}, "timeouts": {Nesting: configschema.NestingList},
		}}},
	}}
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
