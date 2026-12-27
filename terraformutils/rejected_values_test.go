// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"
)

type validateFunc func(cty.Value) int

func (f validateFunc) ValidateResourceConfig(_ string, config cty.Value) providerproto.Diagnostics {
	diags := make(providerproto.Diagnostics, f(config))
	for i := range diags {
		diags[i].Severity = providerproto.DiagnosticError
	}
	return diags
}

type messageFunc func(cty.Value) string

func (f messageFunc) ValidateResourceConfig(_ string, config cty.Value) (diags providerproto.Diagnostics) {
	if message := f(config); message != "" {
		diags = append(diags, providerproto.Diagnostic{Severity: providerproto.DiagnosticError, Summary: message})
	}
	return diags
}

func TestDropDependentValues(t *testing.T) {
	flag := &configschema.Attribute{Type: cty.Bool, Optional: true}
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{"registered": flag, "managed": flag, "strict": flag}}
	validator := &configValidator{
		schema: &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"test_rule": {Block: block}}},
		provider: messageFunc(func(config cty.Value) string {
			switch registered := config.GetAttr("registered"); {
			case !registered.IsNull() && registered.False():
				return "registered can only be true"
			case registered.IsNull() && !config.GetAttr("managed").IsNull():
				return "managed needs the other flag"
			}
			return ""
		}),
	}
	r := NewSimpleResource("id", "example", "test_rule", "test", nil)
	r.Item = map[string]any{"registered": "false", "managed": "false", "strict": "false"}
	validator.dropRejected(t.Context(), &r)
	if want := map[string]any{"strict": "false"}; !reflect.DeepEqual(r.Item, want) {
		t.Errorf("got %#v, want %#v", r.Item, want)
	}
}

// Both objects are empty, and the provider needs exactly one of them.
func TestKeepOneOfTwoEmptyObjects(t *testing.T) {
	object := &configschema.NestedBlock{Nesting: configschema.NestingSingle, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
		"name": {Type: cty.String, Optional: true}}}}
	block := &configschema.Block{BlockTypes: map[string]*configschema.NestedBlock{"shared": object, "group": object}}
	validator := &configValidator{
		schema: &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"test_thing": {Block: block}}},
		provider: messageFunc(func(config cty.Value) string {
			if config.GetAttr("shared").IsNull() == config.GetAttr("group").IsNull() {
				return "exactly one of shared and group is required"
			}
			return ""
		}),
	}
	r := NewSimpleResource("id", "example", "test_thing", "test", nil)
	r.Item = map[string]any{"shared": map[string]any{}, "group": map[string]any{}}
	if dropped := validator.dropRejected(t.Context(), &r); len(r.Item) != 1 || len(dropped) != 1 {
		t.Errorf("got %v after leaving out %d arguments", r.Item, len(dropped))
	}
}

func TestDropRejectedValues(t *testing.T) {
	optional := func(typ cty.Type) *configschema.Attribute { return &configschema.Attribute{Type: typ, Optional: true} }
	block := &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"name": {Type: cty.String, Required: true}, "size": optional(cty.Number), "retries": optional(cty.Number), "parent": optional(cty.String),
		},
		BlockTypes: map[string]*configschema.NestedBlock{"rule": {Nesting: configschema.NestingList, Block: configschema.Block{
			Attributes: map[string]*configschema.Attribute{"port": optional(cty.Number), "strict": optional(cty.Bool)},
		}}},
	}
	schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"test_thing": {Block: block}}}
	zero := func(value cty.Value) bool { return value.IsKnown() && !value.IsNull() && value.RawEquals(cty.Zero) }
	accepts := func(config cty.Value) (problems int) {
		if !zero(config.GetAttr("retries")) {
			problems++ // Zero is a real value here.
		}
		if zero(config.GetAttr("size")) {
			problems++
		}
		for _, rule := range config.GetAttr("rule").AsValueSlice() {
			if zero(rule.GetAttr("port")) || !rule.GetAttr("strict").IsNull() && rule.GetAttr("port").IsNull() {
				problems++
			}
		}
		return problems
	}
	r := NewSimpleResource("id", "example", "test_thing", "test", nil)
	r.Item = map[string]any{
		"name": "", "size": json.Number("0"), "retries": "0", "parent": "${test_parent.tfer--a.id}", "depends_on": []string{"test_parent.tfer--a"},
		"rule": []any{map[string]any{"port": "0", "strict": "false"}, map[string]any{"port": "1", "strict": "false"}},
	}
	calls := 0
	validator := &configValidator{schema: schema, provider: validateFunc(func(config cty.Value) int { calls++; return accepts(config) })}
	validator.dropRejected(t.Context(), &r)
	want := map[string]any{
		"name": "", "retries": "0", "parent": "${test_parent.tfer--a.id}", "depends_on": []string{"test_parent.tfer--a"},
		"rule": []any{map[string]any{}, map[string]any{"port": "1", "strict": "false"}},
	}
	if !reflect.DeepEqual(r.Item, want) {
		t.Errorf("got %#v\nwant %#v", r.Item, want)
	}

	// Nothing to remove needs no validation, and a hopeless case changes nothing.
	calls = 0
	r.Item = map[string]any{"name": "a", "size": "1"}
	validator.dropRejected(t.Context(), &r)
	if calls != 0 {
		t.Errorf("validated %d times without an empty value", calls)
	}
	validator.provider = validateFunc(func(cty.Value) int { return 1 })
	r.Item = map[string]any{"name": "a", "size": "0"}
	validator.dropRejected(t.Context(), &r)
	if !reflect.DeepEqual(r.Item, map[string]any{"name": "a", "size": "0"}) {
		t.Errorf("removed an accepted value: %#v", r.Item)
	}
}

func TestReportsLeftOutArgumentsWithoutValues(t *testing.T) {
	number := &configschema.Attribute{Type: cty.Number, Optional: true}
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{"days": number, "size": number},
		BlockTypes: map[string]*configschema.NestedBlock{"rule": {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"port": number}}}}}
	validator := &configValidator{
		schema: &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"test_thing": {Block: block}}},
		provider: validateFunc(func(config cty.Value) (problems int) {
			for _, rule := range config.GetAttr("rule").AsValueSlice() {
				if !rule.GetAttr("port").IsNull() {
					problems++
				}
			}
			if !config.GetAttr("days").IsNull() {
				problems++
			}
			return problems
		}),
	}
	r := NewSimpleResource("id", "example", "test_thing", "test", nil)
	r.Item = map[string]any{"days": "0", "size": "0", "rule": []any{map[string]any{"port": "0"}, map[string]any{"port": "0"}}}
	dropped := validator.dropRejected(t.Context(), &r)
	if got := describe(dropped); got != "days, rule.port" || len(dropped) != 3 {
		t.Errorf("reported %d arguments: %s", len(dropped), got)
	}
}

func TestSearchForRejectedValuesIsBounded(t *testing.T) {
	number := &configschema.Attribute{Type: cty.Number, Optional: true}
	block := &configschema.Block{BlockTypes: map[string]*configschema.NestedBlock{"rule": {Nesting: configschema.NestingList, Block: configschema.Block{
		Attributes: map[string]*configschema.Attribute{"id": number, "port": number}}}}}
	calls := 0
	rejects := func(id int64) bool { return id == 137 }
	validator := &configValidator{
		schema: &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"test_thing": {Block: block}}},
		provider: validateFunc(func(config cty.Value) (problems int) {
			calls++
			for _, rule := range config.GetAttr("rule").AsValueSlice() {
				id, _ := rule.GetAttr("id").AsBigFloat().Int64()
				if rejects(id) && !rule.GetAttr("port").IsNull() {
					problems++
				}
			}
			return problems
		}),
	}
	resource := func() *Resource {
		rules := make([]any, 200)
		for i := range rules {
			rules[i] = map[string]any{"id": strconv.Itoa(i + 1), "port": "0"}
		}
		r := NewSimpleResource("id", "example", "test_thing", "test", nil)
		r.Item = map[string]any{"rule": rules}
		return &r
	}
	r := resource()
	if dropped := validator.dropRejected(t.Context(), r); len(dropped) != 1 || r.Item["rule"].([]any)[136].(map[string]any)["port"] != nil || calls > 40 {
		t.Errorf("left out %d arguments after %d validations", len(dropped), calls)
	}
	calls, rejects = 0, func(id int64) bool { return id%5 == 0 }
	if dropped := validator.dropRejected(t.Context(), resource()); len(dropped) != 40 {
		t.Errorf("left out %d arguments instead of the 40 rejected ones", len(dropped))
	}
	// What the limit leaves untested stays out, so the result is valid.
	calls, rejects = 0, func(id int64) bool { return id%2 == 0 }
	dropped := validator.dropRejected(t.Context(), resource())
	rejected, untested := split(dropped)
	if len(dropped) < 100 || calls > maxValidations || len(untested) == 0 || len(rejected) == 0 || len(rejected) > 100 {
		t.Errorf("rejected %d arguments and left %d untested after %d validations", len(rejected), len(untested), calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls = 0
	if validator.dropRejected(ctx, resource()); calls > 2 {
		t.Errorf("validated %d times after the import was cancelled", calls)
	}
}

func TestDropRejectedFieldOfObject(t *testing.T) {
	rule := cty.Object(map[string]cty.Type{"cidr": cty.String, "port": cty.Number})
	validator := &configValidator{
		schema: &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"test_thing": {
			Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"ingress": {Type: cty.Set(rule), Optional: true, Computed: true}}}}}},
		provider: messageFunc(func(config cty.Value) string {
			if config.GetAttr("ingress").IsNull() {
				return "ingress is missing"
			}
			for _, rule := range config.GetAttr("ingress").AsValueSlice() {
				if cidr := rule.GetAttr("cidr"); !cidr.IsNull() && cidr.AsString() == "" {
					return "\"\" is not a valid CIDR block"
				}
			}
			return ""
		}),
	}
	r := NewSimpleResource("id", "example", "test_thing", "test", nil)
	r.ObjectArguments = []string{"ingress"} // As a conversion does.
	r.Item = map[string]any{"ingress": []any{map[string]any{"cidr": "", "port": "0"}, map[string]any{"cidr": "10.0.0.0/8", "port": "0"}}}
	dropped := validator.dropRejected(t.Context(), &r)
	want := map[string]any{"ingress": []any{map[string]any{"cidr": nil, "port": "0"}, map[string]any{"cidr": "10.0.0.0/8", "port": "0"}}}
	if !reflect.DeepEqual(r.Item, want) || describe(dropped) != "ingress.cidr" {
		t.Errorf("left out %q: %#v", describe(dropped), r.Item)
	}
}

func TestDropExclusiveComputedArgument(t *testing.T) {
	either := func() *configschema.Attribute {
		return &configschema.Attribute{Type: cty.String, Optional: true, Computed: true}
	}
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"name": either(), "name_prefix": either(), "zone": either(), "size": {Type: cty.Number, Optional: true},
	}}
	validator := &configValidator{
		schema: &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"test_thing": {Block: block}}},
		provider: messageFunc(func(config cty.Value) string {
			if !config.GetAttr("name").IsNull() && !config.GetAttr("name_prefix").IsNull() {
				return `"name": conflicts with name_prefix`
			}
			return ""
		}),
	}
	r := NewSimpleResource("id", "example", "test_thing", "test", nil)
	r.Item = map[string]any{"name": "web-1", "name_prefix": "web-", "zone": "a", "size": "0"}
	validator.dropRejected(t.Context(), &r)
	if want := map[string]any{"name": "web-1", "zone": "a", "size": "0"}; !reflect.DeepEqual(r.Item, want) {
		t.Errorf("got %#v, want %#v", r.Item, want)
	}
}

func TestEscapeLeftLiterals(t *testing.T) {
	parent := NewSimpleResource("id", "a", "test_parent", "test", nil)
	check := newReferenceCheck([]Resource{parent}, func(name string) bool { return strings.HasPrefix(name, "test_") })
	for text, want := range map[string]string{
		"plain $ and % {x}":                     "plain $ and % {x}",
		"${REGION} 100%{x}":                     "$${REGION} 100%%{x}",
		"$${escaped} %%{escaped} ${left}":       "$${escaped} %%{escaped} $${left}",
		"${test_parent.tfer--a.id}":             "${test_parent.tfer--a.id}",
		"www.${test_parent.tfer--a.name}":       "www.${test_parent.tfer--a.name}",
		"${other_type.tfer--a.id}":              "$${other_type.tfer--a.id}",
		"${data.template}":                      "$${data.template}",
		"%{if true}<<%{endif}EOF %{endif} ${x}": "%{if true}<<%{endif}EOF %%{endif} $${x}",
	} {
		r := NewSimpleResource("id", "child", "test_child", "test", nil)
		r.Item = map[string]any{"nested": []any{map[string]any{"text": text}}}
		if err := check.resolve(&r); err != nil {
			t.Fatal(err)
		}
		if got := r.Item["nested"].([]any)[0].(map[string]any)["text"]; got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

// A service can refer to a resource that a filter or a mistake left out.
func TestReferenceOutsideTheOutput(t *testing.T) {
	check := newReferenceCheck(nil, func(name string) bool { return name == "test_router" })
	state := map[string]string{
		"router": "default", "path.#": "1", "path.0.router": "${edge}", "note": "see ${test_router.x.name}", "changed.#": "2", "changed.0.router": "a",
	}
	child := func(item map[string]any) Resource {
		r := NewResource("id", "child", "test_route", "test", state, nil, nil)
		r.Item = item
		return r
	}
	r := child(map[string]any{
		"uris": []string{"${authBaseUrl}/x", "plain"}, "blocks": []map[string]any{{"text": "%{y}"}},
		"router": "${test_router.default.name}", "path": []any{map[string]any{"router": "${test_router.tfer--edge.name}"}},
		"note": "see ${test_router.x.name}", "depends_on": []string{"test_router.tfer--edge", "test_route.tfer--other"},
	})
	if err := check.resolve(&r); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"uris": []string{"$${authBaseUrl}/x", "plain"}, "blocks": []map[string]any{{"text": "%%{y}"}},
		"router": "default", "path": []any{map[string]any{"router": "$${edge}"}},
		"note": "see $${test_router.x.name}", "depends_on": []string{"test_route.tfer--other"},
	}
	if !reflect.DeepEqual(r.Item, want) {
		t.Errorf("got %v, want %v", r.Item, want)
	}
	for _, item := range []map[string]any{
		{"other": "${test_router.default.name}"},
		{"changed": []any{map[string]any{"router": "${test_router.default.name}"}}}, // Could be another item.
	} {
		r := child(item)
		if err := check.resolve(&r); err == nil || !strings.Contains(err.Error(), "test_router.default") {
			t.Errorf("%v: got %v, %v", item, r.Item, err)
		}
	}
}
