// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"
)

func convertState(t *testing.T, block *configschema.Block, state cty.Value) map[string]any {
	t.Helper()
	schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"test_thing": {Block: block}}}
	r := NewSimpleResource("id", "example", "test_thing", "test", nil)
	r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(state, block.ImpliedType(), 0)
	if err := newConversion(schema, "").convert(&r); err != nil {
		t.Fatal(err)
	}
	delete(r.Item, "id")
	return r.Item
}

func TestEmptyValuesThatConfigurationNeeds(t *testing.T) {
	optional := func(typ cty.Type) *configschema.Attribute { return &configschema.Attribute{Type: typ, Optional: true} }
	object := cty.Object(map[string]cty.Type{"cidr": cty.String, "ports": cty.List(cty.Number), "note": cty.String})
	attributes := func(id *configschema.Attribute) *configschema.Block {
		return &configschema.Block{
			Attributes: map[string]*configschema.Attribute{
				"id": id, "name": {Type: cty.String, Required: true}, "zones": {Type: cty.List(cty.String), Required: true},
				"note": optional(cty.String), "groups": optional(cty.Set(cty.String)), "unset": optional(cty.String),
				"labels": optional(cty.Map(cty.String)), "rules": optional(cty.List(object)),
			},
			BlockTypes: map[string]*configschema.NestedBlock{
				"logging": {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"target": optional(cty.String)}}},
				"filter":  {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"target": optional(cty.String)}}},
			},
		}
	}
	target := func(value cty.Value) cty.Value { return cty.ObjectVal(map[string]cty.Value{"target": value}) }
	state := cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal("id"), "name": cty.StringVal(""), "zones": cty.ListValEmpty(cty.String),
		"note": cty.StringVal(""), "groups": cty.SetValEmpty(cty.String), "unset": cty.NullVal(cty.String),
		"labels": cty.MapVal(map[string]cty.Value{"example.com/managed": cty.StringVal("")}),
		"rules": cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{
			"cidr": cty.StringVal("10.0.0.0/8"), "ports": cty.ListValEmpty(cty.Number), "note": cty.NullVal(cty.String),
		})}),
		"logging": cty.ListVal([]cty.Value{target(cty.NullVal(cty.String))}),
		"filter":  cty.ListValEmpty(cty.Object(map[string]cty.Type{"target": cty.String})),
	})
	want := map[string]any{
		"name": "", "zones": []any{}, "labels": map[string]any{"example.com/managed": ""}, "logging": []any{map[string]any{}},
		"rules": []any{map[string]any{"cidr": "10.0.0.0/8", "ports": []any{}, "note": nil}},
	}
	old := convertState(t, attributes(&configschema.Attribute{Type: cty.String, Optional: true, Computed: true}), state)
	if !reflect.DeepEqual(old, want) {
		t.Errorf("old SDK: got %#v\nwant %#v", old, want)
	}
	want["note"], want["groups"] = "", []any{}
	framework := convertState(t, attributes(&configschema.Attribute{Type: cty.String, Computed: true}), state)
	if !reflect.DeepEqual(framework, want) {
		t.Errorf("framework: got %#v\nwant %#v", framework, want)
	}
}

func TestObjectsWithoutValues(t *testing.T) {
	name := &configschema.Attribute{Type: cty.String, Optional: true}
	empty := &configschema.Object{Nesting: configschema.NestingSingle, Attributes: map[string]*configschema.Attribute{}}
	bindings := &configschema.Object{Nesting: configschema.NestingMap, Attributes: map[string]*configschema.Attribute{}}
	location := &configschema.Object{Nesting: configschema.NestingSingle, Attributes: map[string]*configschema.Attribute{
		"shared": {NestedType: empty, Optional: true}, "group": {NestedType: empty, Optional: true},
	}}
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id": {Type: cty.String, Computed: true}, "name": name, "location": {NestedType: location, Required: true}, "browsers": {NestedType: bindings, Optional: true},
		"sync": {NestedType: &configschema.Object{Nesting: configschema.NestingSingle, Attributes: map[string]*configschema.Attribute{"name": name}}, Optional: true, Computed: true},
	}, BlockTypes: map[string]*configschema.NestedBlock{
		"position": {Nesting: configschema.NestingSingle, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"name": name}}},
		"unset":    {Nesting: configschema.NestingSingle, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"name": name}}},
	}}
	inner := map[string]cty.Type{"name": cty.String}
	state := cty.ObjectVal(map[string]cty.Value{
		"id": cty.StringVal("id"), "name": cty.NullVal(cty.String), "browsers": cty.MapVal(map[string]cty.Value{"MAIN.B": cty.EmptyObjectVal}),
		"location": cty.ObjectVal(map[string]cty.Value{"shared": cty.EmptyObjectVal, "group": cty.NullVal(cty.EmptyObject)}),
		"position": cty.ObjectVal(map[string]cty.Value{"name": cty.NullVal(cty.String)}), "unset": cty.NullVal(cty.Object(inner)),
		"sync": cty.ObjectVal(map[string]cty.Value{"name": cty.NullVal(cty.String)}),
	})
	want := map[string]any{"location": map[string]any{"shared": map[string]any{}}, "browsers": map[string]any{"MAIN.B": map[string]any{}}, "position": map[string]any{}}
	if got := convertState(t, block, state); !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v\nwant %#v", got, want)
	}
}

// GitHub leaves these settings out of a response without permission. The API
// accepts only fixed values, so an empty one would break the next update.
func TestGitHubMergeSettingsAreNotWrittenEmpty(t *testing.T) {
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": {Type: cty.String, Optional: true, Computed: true}}}
	state := map[string]cty.Value{"id": cty.StringVal("id")}
	for _, name := range []string{"merge_commit_message", "merge_commit_title", "squash_merge_commit_message", "squash_merge_commit_title"} {
		block.Attributes[name], state[name] = &configschema.Attribute{Type: cty.String, Optional: true}, cty.StringVal("")
	}
	schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"github_repository": {Block: block}}}
	r := NewSimpleResource("id", "example", "github_repository", "github", nil)
	r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(cty.ObjectVal(state), block.ImpliedType(), 0)
	if err := newConversion(schema, "6.13.0").convert(&r); err != nil {
		t.Fatal(err)
	}
	if delete(r.Item, "id"); len(r.Item) != 0 {
		t.Errorf("got %v", r.Item)
	}
}
