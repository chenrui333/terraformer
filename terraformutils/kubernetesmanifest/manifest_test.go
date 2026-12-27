// SPDX-License-Identifier: Apache-2.0

package kubernetesmanifest

import (
	"reflect"
	"testing"
)

func TestConfigFromObjectStripsServerOwnedFields(t *testing.T) {
	object := map[string]interface{}{
		"apiVersion": "example.com/v1",
		"kind":       "Widget",
		"metadata": map[string]interface{}{
			"name":              "sample",
			"namespace":         "default",
			"resourceVersion":   "123",
			"uid":               "uid-123",
			"managedFields":     []interface{}{map[string]interface{}{"manager": "controller"}},
			"creationTimestamp": "2026-05-02T00:00:00Z",
			"labels": map[string]interface{}{
				"app": "sample",
			},
		},
		"spec": map[string]interface{}{
			"replicas": float64(1),
		},
		"status": map[string]interface{}{
			"phase": "Ready",
		},
	}

	manifest := ConfigFromObject(object)

	if _, ok := manifest["status"]; ok {
		t.Fatal("status was not stripped")
	}
	metadata := manifest["metadata"].(map[string]interface{})
	for _, key := range []string{"resourceVersion", "uid", "managedFields", "creationTimestamp"} {
		if _, ok := metadata[key]; ok {
			t.Fatalf("metadata.%s was not stripped", key)
		}
	}
	if metadata["name"] != "sample" {
		t.Fatalf("metadata.name = %v, want %q", metadata["name"], "sample")
	}
	labels := metadata["labels"].(map[string]interface{})
	if labels["app"] != "sample" {
		t.Fatalf("metadata.labels.app = %v, want %q", labels["app"], "sample")
	}

	originalMetadata := object["metadata"].(map[string]interface{})
	if _, ok := originalMetadata["uid"]; !ok {
		t.Fatal("original object metadata.uid was mutated")
	}
	if _, ok := object["status"]; !ok {
		t.Fatal("original object status was mutated")
	}
}

// The provider reads an unset field as null, but takes a null in the manifest
// for a field that was just removed, and never stops planning a change.
func TestConfigFromObjectOmitsUnsetFields(t *testing.T) {
	object := map[string]any{
		"metadata": map[string]any{"name": "sample", "annotations": nil},
		"spec":     map[string]any{"note": nil, "empty": map[string]any{"field": nil}, "list": []any{map[string]any{"a": nil, "b": false}, nil}},
	}
	want := map[string]any{
		"metadata": map[string]any{"name": "sample"},
		"spec":     map[string]any{"empty": map[string]any{}, "list": []any{map[string]any{"b": false}, nil}},
	}
	if got := ConfigFromObject(object); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if len(object["spec"].(map[string]any)) != 3 {
		t.Error("the observed object lost its unset fields")
	}
}
