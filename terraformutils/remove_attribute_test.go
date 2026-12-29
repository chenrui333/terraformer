// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"
)

func TestRemoveAttribute(t *testing.T) {
	newResource := func() Resource {
		r := NewSimpleResource("one", "one", "demo_item", "demo", nil)
		r.Item = map[string]any{"key": "s", "keys": "kept", "login": []any{map[string]any{"user": "a", "key": "s"}, map[string]any{"user": "b"}}}
		r.InstanceState.Attributes = map[string]string{
			"key": "s", "keys": "kept", "login.#": "2", "login.0.user": "a", "login.0.key": "s", "login.1.user": "b",
		}
		r.InstanceState.SetTypedAttributes(json.RawMessage(`{"key":"s","keys":"kept","size":9007199254740993,"login":[{"user":"a","key":"s"},{"user":"b","key":null}]}`))
		return r
	}
	for _, tc := range []struct {
		path, typed string
		item        map[string]any
		gone        string
	}{
		{"key", `{"key":null,"keys":"kept","login":[{"key":"s","user":"a"},{"key":null,"user":"b"}],"size":9007199254740993}`,
			map[string]any{"keys": "kept", "login": []any{map[string]any{"user": "a", "key": "s"}, map[string]any{"user": "b"}}}, "key"},
		{"login.key", `{"key":"s","keys":"kept","login":[{"key":null,"user":"a"},{"key":null,"user":"b"}],"size":9007199254740993}`,
			map[string]any{"key": "s", "keys": "kept", "login": []any{map[string]any{"user": "a"}, map[string]any{"user": "b"}}}, "login.0.key"},
	} {
		r := newResource()
		want := newResource().InstanceState.Attributes
		delete(want, tc.gone)
		if err := r.RemoveAttribute(tc.path); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(r.Item, tc.item) {
			t.Errorf("%s: configuration = %v", tc.path, r.Item)
		}
		if !reflect.DeepEqual(r.InstanceState.Attributes, want) {
			t.Errorf("%s: state = %v", tc.path, r.InstanceState.Attributes)
		}
		if string(r.InstanceState.TypedAttributes) != tc.typed || !r.InstanceState.HasCurrentTypedAttributes() {
			t.Errorf("%s: typed state = %s", tc.path, r.InstanceState.TypedAttributes)
		}
	}
	r := newResource()
	before := string(r.InstanceState.TypedAttributes)
	if err := r.RemoveAttribute("absent.key"); err != nil || string(r.InstanceState.TypedAttributes) != before {
		t.Errorf("an absent attribute changed the state to %s, %v", r.InstanceState.TypedAttributes, err)
	}
}

func TestRemoveAttributeFromMapOfObjects(t *testing.T) {
	r := NewSimpleResource("one", "one", "demo_item", "demo", nil)
	r.Item = map[string]any{"logins": map[string]any{"a": map[string]any{"user": "a", "key": "s"}, "key": map[string]any{"user": "b"}}}
	r.InstanceState.Attributes = map[string]string{"logins.%": "1", "logins.a.user": "a", "logins.a.key": "s"}
	r.InstanceState.SetTypedAttributes(json.RawMessage(`{"logins":{"a":{"user":"a","key":"s"},"key":{"user":"b","key":"s"}}}`))
	if err := r.RemoveAttribute("logins.*.key"); err != nil {
		t.Fatal(err)
	}
	if want := (map[string]any{"logins": map[string]any{"a": map[string]any{"user": "a"}, "key": map[string]any{"user": "b"}}}); !reflect.DeepEqual(r.Item, want) {
		t.Errorf("configuration = %v", r.Item)
	}
	if want := (map[string]string{"logins.%": "1", "logins.a.user": "a"}); !reflect.DeepEqual(r.InstanceState.Attributes, want) {
		t.Errorf("state = %v", r.InstanceState.Attributes)
	}
	if got := string(r.InstanceState.TypedAttributes); got != `{"logins":{"a":{"key":null,"user":"a"},"key":{"key":null,"user":"b"}}}` {
		t.Errorf("typed state = %s", got)
	}
}

// The old plugin SDK computes a missing collection again in the next plan, but
// keeps an empty one. The plugin framework tells null from empty, and an
// argument that the configuration leaves out is null there.
func TestRemovedCollections(t *testing.T) {
	for _, tc := range []struct {
		name  string
		id    configschema.Attribute
		typed string
		flat  map[string]string
	}{
		{"old SDK", configschema.Attribute{Type: cty.String, Optional: true, Computed: true},
			`{"id":"one","key":null,"names":[],"unset":null,"vars":{}}`, map[string]string{"id": "one", "names.#": "0", "vars.%": "0"}},
		{"framework", configschema.Attribute{Type: cty.String, Computed: true},
			`{"id":"one","key":null,"names":null,"unset":null,"vars":null}`, map[string]string{"id": "one"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			block := &configschema.Block{Attributes: map[string]*configschema.Attribute{
				"id": &tc.id, "key": {Type: cty.String, Computed: true}, "names": {Type: cty.List(cty.String), Computed: true},
				"vars": {Type: cty.Map(cty.String), Optional: true, Computed: true}, "unset": {Type: cty.Map(cty.String), Computed: true},
			}}
			r := NewResource("one", "one", "demo_item", "demo", map[string]string{
				"id": "one", "key": "s", "names.#": "1", "names.0": "s", "vars.%": "2", "vars.A": "s", "vars.b.%": "s",
			}, nil, nil)
			r.InstanceState.SetTypedAttributes(json.RawMessage(`{"id":"one","key":"s","names":["s"],"unset":null,"vars":{"A":"s","b.%":"s"}}`))
			schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{"demo_item": {Block: block}}}
			if err := newConversion(schema, "").convert(&r); err != nil {
				t.Fatal(err)
			}
			if err := r.RemoveAttribute("key", "names", "vars", "unset"); err != nil {
				t.Fatal(err)
			}
			if len(r.Item) != 0 && !reflect.DeepEqual(r.Item, map[string]any{"id": "one"}) {
				t.Errorf("configuration = %v", r.Item)
			}
			if !reflect.DeepEqual(r.InstanceState.Attributes, tc.flat) {
				t.Errorf("state = %v, want %v", r.InstanceState.Attributes, tc.flat)
			}
			if got := string(r.InstanceState.TypedAttributes); got != tc.typed {
				t.Errorf("typed state = %s, want %s", got, tc.typed)
			}
		})
	}
}

func TestOmitZero(t *testing.T) {
	var s Service
	for _, kind := range []string{"demo_item", "demo_other"} {
		r := NewSimpleResource("one", "one", kind, "demo", nil)
		r.InstanceState.Attributes["limits.0.max"] = "0"
		r.Item = map[string]any{"max": "0", "min": json.Number("0"), "limits": []any{
			map[string]any{"max": "0", "min": "0"}, map[string]any{"max": "10"},
		}}
		s.Resources = append(s.Resources, r)
	}
	s.OmitZero("demo_item", "limits.max", "min", "absent.max")
	want := map[string]any{"max": "0", "limits": []any{map[string]any{"min": "0"}, map[string]any{"max": "10"}}}
	if got := s.Resources[0].Item; !reflect.DeepEqual(got, want) {
		t.Errorf("configuration = %v, want %v", got, want)
	}
	if s.Resources[0].InstanceState.Attributes["limits.0.max"] != "0" {
		t.Error("the state changed")
	}
	if s.Resources[1].Item["min"] != json.Number("0") {
		t.Error("another resource type changed")
	}
}
