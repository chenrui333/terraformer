// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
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
