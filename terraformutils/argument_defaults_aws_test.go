//go:build !tfm_select || tfm_aws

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

// The old plugin SDK gives an argument that is left out its default. An empty
// value of the object would change with the next plan.
func TestEmptyValueInsteadOfDefault(t *testing.T) {
	text := &configschema.Attribute{Type: cty.String, Optional: true}
	schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{}}
	version := "6.75.0"
	convert := func(kind string, block *configschema.Block, state cty.Value) map[string]any {
		schema.ResourceTypes[kind] = configschema.Schema{Block: block}
		r := NewSimpleResource("id", "example", kind, "aws", nil)
		r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(state, block.ImpliedType(), 0)
		if err := newConversion(schema, version).convert(&r); err != nil {
			t.Fatal(err)
		}
		delete(r.Item, "id")
		return r.Item
	}
	id := &configschema.Attribute{Type: cty.String, Optional: true, Computed: true}
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": id, "comment": text, "delegation_set_id": text}}
	state := map[string]cty.Value{"id": cty.StringVal("id"), "comment": cty.StringVal(""), "delegation_set_id": cty.StringVal("")}
	if got, want := convert("aws_route53_zone", block, cty.ObjectVal(state)), map[string]any{"comment": ""}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
	state["comment"] = cty.NullVal(cty.String)
	if got := convert("aws_route53_zone", block, cty.ObjectVal(state)); len(got) != 0 {
		t.Errorf("unset: got %#v", got)
	}
	source := configschema.Block{Attributes: map[string]*configschema.Attribute{"auth_source": text, "auth_type": text}}
	nested := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": id}, BlockTypes: map[string]*configschema.NestedBlock{
		"mongodb_settings": {Nesting: configschema.NestingList, Block: source},
	}}
	got := convert("aws_dms_endpoint", nested, cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal("id"), "mongodb_settings": cty.ListVal([]cty.Value{
		cty.ObjectVal(map[string]cty.Value{"auth_source": cty.StringVal(""), "auth_type": cty.StringVal("")}),
	})}))
	if want := map[string]any{"mongodb_settings": []any{map[string]any{"auth_source": ""}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("nested: got %#v, want %#v", got, want)
	}
	// An empty value is only known to be right for the versions that were tested.
	state["comment"] = cty.StringVal("")
	for other, kept := range map[string]bool{"6.75.3": true, "6.76.0": false, "6.7.50": false, "5.75.0": false, "": false} {
		version = other
		if _, ok := convert("aws_route53_zone", block, cty.ObjectVal(state))["comment"]; ok != kept {
			t.Errorf("version %q: kept = %v", other, ok)
		}
	}
}
