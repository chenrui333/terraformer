// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"slices"
	"testing"
)

func TestPrivateHeaders(t *testing.T) {
	r := NewSimpleResource("one", "one", "demo_item", "demo", nil)
	r.Item = map[string]any{
		"headers": map[string]any{"Content-Type": "application/json", "Authorization": "a"},
		"step":    []any{map[string]any{"headers": map[string]any{"x-api-key": "b"}}, map[string]any{"name": "last"}},
		"sink": []any{map[string]any{"extra": []any{
			map[string]any{"header": "User-Agent", "value": "probe"}, map[string]any{"header": "X-Token", "value": "c"},
		}}},
	}
	got := PrivateHeaders(&r, "headers", "step.headers", "sink.extra", "absent.headers")
	slices.Sort(got)
	if !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("values = %q, want those of the private headers", got)
	}
}

// Common headers are not worth a warning about sensitive values.
func TestPlainHeadersAreNotSensitive(t *testing.T) {
	path := []string{"headers"}
	if holdsValue(map[string]any{"headers": map[string]any{"Content-Type": "application/json"}}, path) {
		t.Error("a plain header counts as a sensitive value")
	}
	if !holdsValue(map[string]any{"headers": map[string]any{"Accept": "*/*", "Authorization": "a"}}, path) {
		t.Error("a private header does not count as a sensitive value")
	}
}
