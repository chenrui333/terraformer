// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"slices"
	"strings"
	"testing"
)

func TestPrivateHeaders(t *testing.T) {
	r := NewSimpleResource("one", "one", "demo_item", "demo", nil)
	r.Item = map[string]any{
		"headers": map[string]any{"Content-Type": "application/json", "Authorization": "a", "header": "Accept"},
		"step":    []any{map[string]any{"headers": map[string]any{"x-api-key": "b"}}, map[string]any{"name": "last"}},
		"sink": []any{map[string]any{"extra": []any{
			map[string]any{"header": "User-Agent", "value": "probe"}, map[string]any{"header": "X-Token", "value": "c"},
		}}},
	}
	got := PrivateHeaders(&r, "headers", "step.headers", "sink.extra", "absent.headers")
	slices.Sort(got)
	if !slices.Equal(got, []string{"Accept", "a", "b", "c"}) {
		t.Errorf("values = %q, want those of the private headers", got)
	}
}

// Common headers are not worth a warning about sensitive values.
func TestPlainHeadersAreNotReported(t *testing.T) {
	r := NewSimpleResource("one", "one", "demo_item", "demo", nil)
	r.Item = map[string]any{
		"plain_headers": map[string]any{"Content-Type": "application/json"},
		"headers":       map[string]any{"Accept": "*/*", "Authorization": "a"},
		"text":          map[string]any{"headers": "X-Token=a"},
		"data":          map[string]any{"user-agent": "a"},
		"sink": []any{map[string]any{
			"custom_headers": []any{map[string]any{"header": "Content-Type", "value": "application/json"}},
			"signed_headers": []any{map[string]any{"header": "X-Token", "value": "a"}},
		}},
	}
	for path, want := range map[string]bool{
		"plain_headers": false, "headers": true, "text.headers": true, "data": true, "absent": false,
		"sink.custom_headers": false, "sink.signed_headers": true,
	} {
		if got := holdsSensitiveValue(&r, strings.Split(path, ".")); got != want {
			t.Errorf("%s: reported = %t, want %t", path, got, want)
		}
	}
}
