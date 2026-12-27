// SPDX-License-Identifier: Apache-2.0

package credentials

import (
	"reflect"
	"slices"
	"testing"
)

func TestExpandFlatState(t *testing.T) {
	got := expand(map[string]string{
		"id": "a", "tags.%": "2", "tags.team": "ops", "tags.team.name": "platform",
		"origin.#": "1", "origin.42.custom_header.#": "1", "origin.42.custom_header.7.value": "v",
		"numbers.%": "1", "numbers.1": "one", "empty.#": "0",
	})
	want := map[string]any{
		"id": "a", "tags": map[string]any{"team": map[string]any{"": "ops", "name": "platform"}},
		"origin":  []any{map[string]any{"custom_header": []any{map[string]any{"value": "v"}}}},
		"numbers": map[string]any{"1": "one"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPrivateHeaders(t *testing.T) {
	values := map[string]any{
		"headers": map[string]any{"Content-Type": "application/json", "Authorization": "a", "header": "Accept"},
		"step":    []any{map[string]any{"headers": map[string]any{"x-api-key": "b"}}, map[string]any{"name": "last"}},
		"sink": []any{map[string]any{"extra": []any{
			map[string]any{"header": "User-Agent", "value": "probe"}, map[string]any{"header": "X-Token", "value": "c"},
		}}},
		"text": "Accept=application/json, X-Key=d", "plain": "accept=text/html,application/xml;q=0.9,*/*;q=0.8",
		"hooks": []any{map[string]any{"key": "Host", "value": "example.com"}, map[string]any{"key": "X-Hook", "value": "e"}},
		"key":   map[string]any{"key": "g"}, "keys": map[string]any{"key": []any{"g"}},
		"tracing": map[string]any{"X-Forwarded-Proto": "https", "traceparent": "00-a-b-01", "X-B3-TraceId": "a", "X-Datadog-Trace-Id": "1", "Connection": "close"},
		"referer": []any{map[string]any{"Referer": "https://example.com/?token=h"}, map[string]any{"Referer": "https://example.com/a", "Origin": "https://example.com"}},
		"lists":   map[string]any{"Host": []any{"example.com"}, "X-List": []any{"f"}},
	}
	got := PrivateHeaders(values, "headers", "step.headers", "sink.extra", "absent.headers", "text", "plain", "hooks", "lists", "key", "keys", "tracing", "referer")
	slices.Sort(got)
	// A map that has a key named "header" is still read by name.
	if !slices.Equal(got, []string{"?", "?", "Accept", "a", "b", "c", "d", "e", "g", "https://example.com/?token=h"}) {
		t.Errorf("values = %q, want those of the private headers", got)
	}
}
