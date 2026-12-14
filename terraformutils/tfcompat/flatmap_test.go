// Copyright HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package tfcompat

import (
	"strconv"
	"testing"

	"github.com/zclconf/go-cty/cty"
)

func FuzzFlatmapListCount(f *testing.F) {
	for _, count := range []string{"0", "1", "2", "-1", "9223372036854775807", "bad", UnknownVariableValue} {
		f.Add(count)
	}
	ty := cty.Object(map[string]cty.Type{"items": cty.List(cty.String)})
	f.Fuzz(func(t *testing.T, count string) {
		value, err := HCL2ValueFromFlatmap(map[string]string{"items.#": count, "items.0": "first"}, ty)
		if count == UnknownVariableValue {
			if err != nil || value.GetAttr("items").IsKnown() {
				t.Fatalf("unknown count not preserved: %v", err)
			}
			return
		}
		n, parseErr := strconv.Atoi(count)
		if err != nil {
			if parseErr == nil && n >= 0 && n <= 2 {
				t.Fatalf("rejected valid count %d: %v", n, err)
			}
			return
		}
		items := value.GetAttr("items")
		if parseErr != nil || n < 0 || items.LengthInt() != n {
			t.Fatalf("invalid decoded length for count %q", count)
		}
		if n > 0 && items.Index(cty.NumberIntVal(0)).AsString() != "first" {
			t.Fatal("list lost its first entry")
		}
	})
}

func TestHCL2ValueFromFlatmapList(t *testing.T) {
	tests := []struct {
		name    string
		m       map[string]string
		ty      cty.Type
		wantLen int
	}{
		{
			"two string elements",
			map[string]string{"tags.#": "2", "tags.0": "web", "tags.1": "prod"},
			cty.Object(map[string]cty.Type{"tags": cty.List(cty.String)}),
			2,
		},
		{
			"empty list",
			map[string]string{"tags.#": "0"},
			cty.Object(map[string]cty.Type{"tags": cty.List(cty.String)}),
			0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			val, err := HCL2ValueFromFlatmap(tc.m, tc.ty)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			tags := val.GetAttr("tags")
			if !tags.IsKnown() {
				t.Fatal("tags is unknown")
			}
			if tags.IsNull() && tc.wantLen > 0 {
				t.Fatal("tags is null")
			}
			if !tags.IsNull() && tags.LengthInt() != tc.wantLen {
				t.Errorf("tags length = %d, want %d", tags.LengthInt(), tc.wantLen)
			}
		})
	}
}

func TestHCL2ValueFromFlatmapListUnknown(t *testing.T) {
	m := map[string]string{"tags.#": UnknownVariableValue}
	ty := cty.Object(map[string]cty.Type{"tags": cty.List(cty.String)})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	tags := val.GetAttr("tags")
	if tags.IsKnown() {
		t.Error("tags should be unknown")
	}
}

func TestHCL2ValueFromFlatmapMap(t *testing.T) {
	tests := []struct {
		name    string
		m       map[string]string
		ty      cty.Type
		wantLen int
	}{
		{
			"two entries",
			map[string]string{"labels.%": "2", "labels.env": "prod", "labels.team": "infra"},
			cty.Object(map[string]cty.Type{"labels": cty.Map(cty.String)}),
			2,
		},
		{
			"empty map",
			map[string]string{"labels.%": "0"},
			cty.Object(map[string]cty.Type{"labels": cty.Map(cty.String)}),
			0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			val, err := HCL2ValueFromFlatmap(tc.m, tc.ty)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			labels := val.GetAttr("labels")
			if !labels.IsKnown() {
				t.Fatal("labels is unknown")
			}
			if labels.IsNull() && tc.wantLen > 0 {
				t.Fatal("labels is null")
			}
			if !labels.IsNull() && labels.LengthInt() != tc.wantLen {
				t.Errorf("labels length = %d, want %d", labels.LengthInt(), tc.wantLen)
			}
		})
	}
}

func TestHCL2ValueFromFlatmapMapUnknown(t *testing.T) {
	m := map[string]string{"labels.%": UnknownVariableValue}
	ty := cty.Object(map[string]cty.Type{"labels": cty.Map(cty.String)})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	labels := val.GetAttr("labels")
	if labels.IsKnown() {
		t.Error("labels should be unknown")
	}
}

func TestHCL2ValueFromFlatmapMapOfLists(t *testing.T) {
	m := map[string]string{
		"pools.%":       "3",
		"pools.EU.#":    "1",
		"pools.EU.0":    "pool-eu",
		"pools.US.#":    "2",
		"pools.US.0":    "pool-us-a",
		"pools.US.1":    "pool-us-b",
		"pools.X.Foo.#": "1",
		"pools.X.Foo.0": "pool-dotted-key",
	}
	ty := cty.Object(map[string]cty.Type{"pools": cty.Map(cty.List(cty.String))})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	pools := val.GetAttr("pools")
	if !pools.IsKnown() {
		t.Fatal("pools is unknown")
	}
	if pools.IsNull() {
		t.Fatal("pools is null")
	}
	poolMap := pools.AsValueMap()
	if len(poolMap) != 3 {
		t.Fatalf("pools length = %d, want 3", len(poolMap))
	}
	if poolMap["US"].LengthInt() != 2 {
		t.Errorf("pools[US] length = %d, want 2", poolMap["US"].LengthInt())
	}
	if poolMap["EU"].LengthInt() != 1 {
		t.Errorf("pools[EU] length = %d, want 1", poolMap["EU"].LengthInt())
	}
	if _, ok := poolMap["X"]; ok {
		t.Fatal("pools unexpectedly contains truncated key X")
	}
	dotted, ok := poolMap["X.Foo"]
	if !ok {
		t.Fatal("pools does not contain dotted key X.Foo")
	}
	if dotted.LengthInt() != 1 {
		t.Errorf("pools[X.Foo] length = %d, want 1", dotted.LengthInt())
	}
	dottedValues := dotted.AsValueSlice()
	if dottedValues[0].AsString() != "pool-dotted-key" {
		t.Errorf("pools[X.Foo][0] = %q, want %q", dottedValues[0].AsString(), "pool-dotted-key")
	}
}

func TestHCL2ValueFromFlatmapMapOfListsWithUnknownElement(t *testing.T) {
	m := map[string]string{
		"pools.%":       "1",
		"pools.X.Foo.#": "1",
		"pools.X.Foo.0": UnknownVariableValue,
	}
	ty := cty.Object(map[string]cty.Type{"pools": cty.Map(cty.List(cty.String))})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	pools := val.GetAttr("pools").AsValueMap()
	if _, ok := pools["X.Foo.0"]; ok {
		t.Fatal("pools unexpectedly contains unknown list element as map key X.Foo.0")
	}
	dotted, ok := pools["X.Foo"]
	if !ok {
		t.Fatal("pools does not contain dotted key X.Foo")
	}
	if dotted.LengthInt() != 1 {
		t.Fatalf("pools[X.Foo] length = %d, want 1", dotted.LengthInt())
	}
	values := dotted.AsValueSlice()
	if values[0].IsKnown() {
		t.Fatal("pools[X.Foo][0] should be unknown")
	}
}

func TestHCL2ValueFromFlatmapMapOfObjectsWithDottedUnknownKey(t *testing.T) {
	m := map[string]string{
		"headers.%":          "1",
		"headers.X.Foo.name": UnknownVariableValue,
	}
	ty := cty.Object(map[string]cty.Type{
		"headers": cty.Map(cty.Object(map[string]cty.Type{
			"name": cty.String,
		})),
	})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	headers := val.GetAttr("headers").AsValueMap()
	if _, ok := headers["X.Foo.name"]; ok {
		t.Fatal("headers unexpectedly contains nested attribute path as map key X.Foo.name")
	}
	dotted, ok := headers["X.Foo"]
	if !ok {
		t.Fatal("headers does not contain dotted key X.Foo")
	}
	name := dotted.GetAttr("name")
	if name.IsKnown() {
		t.Fatal("headers[X.Foo].name should be unknown")
	}
}

func TestHCL2ValueFromFlatmapMapOfObjectsWithPrefixCollidingDottedKeys(t *testing.T) {
	m := map[string]string{
		"headers.%":           "2",
		"headers.X.name":      "short",
		"headers.X.name.name": "long",
	}
	ty := cty.Object(map[string]cty.Type{
		"headers": cty.Map(cty.Object(map[string]cty.Type{
			"name": cty.String,
		})),
	})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	headers := val.GetAttr("headers").AsValueMap()
	if len(headers) != 2 {
		t.Fatalf("headers length = %d, want 2", len(headers))
	}
	short, ok := headers["X"]
	if !ok {
		t.Fatal("headers does not contain key X")
	}
	if name := short.GetAttr("name").AsString(); name != "short" {
		t.Errorf("headers[X].name = %q, want %q", name, "short")
	}
	dotted, ok := headers["X.name"]
	if !ok {
		t.Fatal("headers does not contain dotted key X.name")
	}
	if name := dotted.GetAttr("name").AsString(); name != "long" {
		t.Errorf("headers[X.name].name = %q, want %q", name, "long")
	}
}

func FuzzSetNullRoundTrip(f *testing.F) {
	f.Add("alpha", true)
	f.Add("", false)
	f.Fuzz(func(t *testing.T, text string, mixed bool) {
		if text == UnknownVariableValue {
			t.Skip()
		}
		s := cty.StringVal(text)
		for _, element := range []cty.Value{
			s,
			cty.ListVal([]cty.Value{s}),
			cty.SetVal([]cty.Value{s}),
			cty.MapVal(map[string]cty.Value{"key": s}),
		} {
			values := []cty.Value{cty.NullVal(element.Type())}
			if mixed {
				values = append(values, element)
			}
			want := cty.ObjectVal(map[string]cty.Value{"items": cty.SetVal(values)})
			got, err := HCL2ValueFromFlatmap(FlatmapValueFromHCL2(want), want.Type())
			if err != nil || !got.RawEquals(want) {
				t.Errorf("set of %s: got %#v, %v; want %#v", element.Type().FriendlyName(), got, err, want)
			}
		}
	})
}

func TestHCL2ValueFromFlatmapSet(t *testing.T) {
	m := map[string]string{"ids.#": "2", "ids.12345": "a", "ids.67890": "b"}
	ty := cty.Object(map[string]cty.Type{"ids": cty.Set(cty.String)})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	ids := val.GetAttr("ids")
	if !ids.IsKnown() {
		t.Fatal("ids is unknown")
	}
	if ids.LengthInt() != 2 {
		t.Errorf("ids length = %d, want 2", ids.LengthInt())
	}
}

func TestHCL2ValueFromFlatmapTuple(t *testing.T) {
	m := map[string]string{"pair.#": "2", "pair.0": "hello", "pair.1": "world"}
	ty := cty.Object(map[string]cty.Type{
		"pair": cty.Tuple([]cty.Type{cty.String, cty.String}),
	})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	pair := val.GetAttr("pair")
	if !pair.IsKnown() {
		t.Fatal("pair is unknown")
	}
	if pair.LengthInt() != 2 {
		t.Errorf("pair length = %d, want 2", pair.LengthInt())
	}
}

func TestHCL2ValueFromFlatmapTupleUnknown(t *testing.T) {
	m := map[string]string{"pair.#": UnknownVariableValue}
	ty := cty.Object(map[string]cty.Type{
		"pair": cty.Tuple([]cty.Type{cty.String, cty.String}),
	})

	val, err := HCL2ValueFromFlatmap(m, ty)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	pair := val.GetAttr("pair")
	if pair.IsKnown() {
		t.Error("pair should be unknown")
	}
}
