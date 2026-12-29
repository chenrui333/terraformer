// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSeededTypes(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "a.go"), []byte(`package a

const vpc = "x_vpc"

var none = map[string]any{}
var kinds = []string{"x_loop_one", "x_loop_two"}

func ignored() { r := NewSimpleResource("a", "a", vpc, "x", nil); r.IgnoreKeys = append(r.IgnoreKeys, "^b$") }
func added()   { NewResource("a", "a", "x_added", "x", nil, nil, map[string]any{"b": "c"}) }
func plain()   { NewResource("a", "a", "x_plain", "x", nil, nil, none); NewResource("a", "a", "x_plain", "x", nil, nil, map[string]any{}) }
func build(kind string) R { return R{IgnoreKeys: list(kind)} }
func middle(kind string) R { return build(kind) }
func caller()  { middle("x_called") }
func loop()    { for _, kind := range kinds { build(kind) } }
var lazy = func() { r.AdditionalFields["b"] = "x_lazy" }
func reads()   { _ = r.IgnoreKeys; _ = "x_read" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Seeded(directory, []string{"x_vpc", "x_added", "x_plain", "x_called", "x_loop_one", "x_loop_two", "x_read", "x_lazy"})
	if want := []string{"x_added", "x_called", "x_lazy", "x_loop_one", "x_loop_two", "x_vpc"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q (%v), want %q", got, err, want)
	}
}

func TestEmptyRules(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "a.go"), []byte(`package a

var rules = []string{"tags."}

func direct()   { NewSimpleResource("a", "a", "x_direct", "x", rules) }
func none()     { NewResource("a", "a", "x_none", "x", nil, nil, nil); NewResource("a", "a", "x_none", "x", nil, []string{}, nil) }
func more()     { NewSimpleResource("a", "a", "x_more", "x", append(slices.Clone(rules), "^b$")) }
func two()      { NewSimpleResource("a", "a", "x_two", "x", rules); NewSimpleResource("a", "a", "x_two", "x", nil) }
func dynamic()  { NewSimpleResource("a", "a", "x_dynamic", "x", load()) }
func add(id, kind string, allow []string) { NewSimpleResource(id, id, kind, "x", allow) }
func callers()  { add("a", "x_passed", rules); add("a", "x_passed_none", nil) }
func prefixed(kind string) { NewSimpleResource("a", "a", "x_"+kind, "x", rules) }
func short()    { prefixed("short") }
func loop()     { for _, kind := range []string{"x_loop"} { NewSimpleResource("a", "a", kind, "x", rules) } }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	rules, unclear, err := EmptyRules(directory, []string{"x_direct", "x_none", "x_more", "x_two", "x_dynamic", "x_passed", "x_passed_none", "x_short", "x_loop", "x_missing"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"x_dynamic", "x_two"}; !slices.Equal(unclear, want) {
		t.Errorf("unclear = %q, want %q", unclear, want)
	}
	tags := []string{"tags."}
	want := map[string][]string{"x_direct": tags, "x_none": nil, "x_more": {"tags.", "^b$"}, "x_passed": tags, "x_passed_none": nil, "x_short": tags, "x_loop": tags}
	if !maps.EqualFunc(rules, want, slices.Equal[[]string]) {
		t.Errorf("rules = %q, want %q", rules, want)
	}
}
