// SPDX-License-Identifier: Apache-2.0

package tfcompat

import (
	"encoding/json"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func TestTypedStateTracksEmptyAttributeKeys(t *testing.T) {
	s := InstanceState{Attributes: map[string]string{"old": ""}}
	s.SetTypedAttributes(json.RawMessage(`{"old":""}`))
	if !s.HasCurrentTypedAttributes() {
		t.Fatal("unchanged empty value invalidated the snapshot")
	}
	delete(s.Attributes, "old")
	s.Attributes["new"] = ""
	if s.HasCurrentTypedAttributes() {
		t.Fatal("renaming an empty attribute retained stale typed state")
	}
}

func TestInstanceInfoResourceAddress(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		info *InstanceInfo
		want string
	}{
		{
			name: "fully qualified import id",
			info: &InstanceInfo{Type: "aws_vpc", Id: "aws_vpc.tfer--main"},
			want: "aws_vpc.tfer--main",
		},
		{
			name: "raw provider id fallback",
			info: &InstanceInfo{Type: "aws_vpc", Id: "vpc-123456"},
			want: "aws_vpc.vpc-123456",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.info.ResourceAddress().String(); got != tc.want {
				t.Fatalf("ResourceAddress() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResourceAddressStringNil(t *testing.T) {
	t.Parallel()

	var address *ResourceAddress
	if got := address.String(); got != "" {
		t.Fatalf("nil ResourceAddress.String() = %q, want empty string", got)
	}
}

func TestNewInstanceStateShimmedFromValue(t *testing.T) {
	t.Parallel()

	state := NewInstanceStateShimmedFromValue(cty.ObjectVal(map[string]cty.Value{
		"id":   cty.StringVal("vpc-123"),
		"name": cty.StringVal("main"),
	}), cty.Object(map[string]cty.Type{"id": cty.String, "name": cty.String}), 7)

	if state.ID != "vpc-123" {
		t.Fatalf("ID = %q, want %q", state.ID, "vpc-123")
	}
	if got := state.Attributes["name"]; got != "main" {
		t.Fatalf("name attribute = %q, want %q", got, "main")
	}
	if got := state.Meta["schema_version"]; got != 7 {
		t.Fatalf("schema_version = %#v, want 7", got)
	}

	var typed map[string]interface{}
	if err := json.Unmarshal(state.TypedAttributes, &typed); err != nil {
		t.Fatal(err)
	}
	if got := typed["id"].(string); got != "vpc-123" {
		t.Fatalf("typed id attribute = %q, want %q", got, "vpc-123")
	}
	if got := typed["name"].(string); got != "main" {
		t.Fatalf("typed name attribute = %q, want %q", got, "main")
	}
}

func FuzzInstanceStateRoundTrip(f *testing.F) {
	f.Add("discovery", "team.scope", "", false, int64(9007199254740993))
	f.Add("existing", "", "a.b", true, int64(-42))
	f.Add("", "nested.key", "x", true, int64(0))
	f.Fuzz(func(t *testing.T, id, key, label string, enabled bool, size int64) {
		// Flatmap reserves a sentinel for unknown strings.
		if id == UnknownVariableValue || label == UnknownVariableValue {
			t.Skip()
		}
		input := cty.ObjectVal(map[string]cty.Value{
			"id":      cty.StringVal("existing"),
			"enabled": cty.BoolVal(enabled),
			"size":    cty.NumberIntVal(size),
			"labels":  cty.MapVal(map[string]cty.Value{key: cty.ListVal([]cty.Value{cty.StringVal(label)})}),
		})
		state := NewInstanceStateShimmedFromValue(input, input.Type(), 1)
		state.ID = id
		got, err := state.AttrsAsObjectValue(input.Type())
		if err != nil {
			t.Fatal(err)
		}
		want := input.AsValueMap()
		if id != "" {
			want["id"] = cty.StringVal(id)
		}
		if !got.RawEquals(cty.ObjectVal(want)) {
			t.Fatalf("round trip changed the seed: %#v", got)
		}
		if state.Attributes["id"] != "existing" || !state.HasCurrentTypedAttributes() {
			t.Fatal("preparing the prior state mutated the discovery attributes")
		}
	})
}

func TestInstanceStateAttrsAsObjectValue(t *testing.T) {
	t.Parallel()

	state := &InstanceState{
		ID: "vpc-123",
		Attributes: map[string]string{
			"name": "main",
		},
	}
	objectType := cty.Object(map[string]cty.Type{
		"id":   cty.String,
		"name": cty.String,
	})

	value, err := state.AttrsAsObjectValue(objectType)
	if err != nil {
		t.Fatal(err)
	}
	if got := value.GetAttr("id").AsString(); got != "vpc-123" {
		t.Fatalf("id attribute = %q, want %q", got, "vpc-123")
	}
	if got := value.GetAttr("name").AsString(); got != "main" {
		t.Fatalf("name attribute = %q, want %q", got, "main")
	}
}

// No state can hold an unknown value, so it must not become a string or null.
func TestUnknownDynamicValueIsRejected(t *testing.T) {
	typ := cty.Object(map[string]cty.Type{"any": cty.DynamicPseudoType})
	for _, unknown := range []cty.Value{cty.DynamicVal, cty.UnknownVal(cty.String), cty.TupleVal([]cty.Value{cty.UnknownVal(cty.Bool)})} {
		value := cty.ObjectVal(map[string]cty.Value{"any": unknown})
		if raw, err := MarshalTypedAttributesFromValue(value, typ); err == nil {
			t.Errorf("encoded %#v as %s", unknown, raw)
		}
	}
}

func TestAttrsAsObjectValueWithUnevenBlocks(t *testing.T) {
	optional := func(name string, typ cty.Type) cty.Type {
		return cty.ObjectWithOptionalAttrs(map[string]cty.Type{name: typ}, []string{name})
	}
	typ := optional("rules", cty.List(optional("response", cty.List(optional("status", cty.Number)))))
	attributes := map[string]string{"rules.#": "2", "rules.0.response.#": "1", "rules.0.response.0.status": "403"}
	response := cty.List(cty.Object(map[string]cty.Type{"status": cty.Number}))
	want := cty.ObjectVal(map[string]cty.Value{"rules": cty.ListVal([]cty.Value{
		cty.ObjectVal(map[string]cty.Value{"response": cty.ListVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{"status": cty.NumberIntVal(403)})})}),
		cty.ObjectVal(map[string]cty.Value{"response": cty.NullVal(response)}),
	})})
	for name, read := range map[string]func() (cty.Value, error){
		"state":   func() (cty.Value, error) { return (&InstanceState{Attributes: attributes}).AttrsAsObjectValue(typ) },
		"flatmap": func() (cty.Value, error) { return HCL2ValueFromFlatmap(attributes, typ) },
	} {
		if got, err := read(); err != nil || !got.RawEquals(want) {
			t.Errorf("%s: got %#v, %v", name, got, err)
		}
	}
}
