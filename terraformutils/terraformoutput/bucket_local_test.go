//go:build tfm_local

// SPDX-License-Identifier: Apache-2.0
package terraformoutput

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestLocalOnlyRejectsRemotePublication(t *testing.T) {
	dir := t.TempDir()
	generation := Generation{Path: dir, Owner: "demo", Counts: map[string]int{"demo": 0}, Render: func(string) ([]byte, error) {
		t.Fatal("rendered state before rejecting the unsupported backend")
		return nil, nil
	}}
	err := Publish(t.Context(), []Generation{generation}, &BucketState{Name: "example"})
	if err == nil || !strings.Contains(err.Error(), "without tfm_local") {
		t.Fatalf("expected bucket mode guidance, got %v", err)
	}
	if err := Recover(t.Context(), []string{dir}, &BucketState{Name: "example"}); !errors.Is(err, errLocalOnly) {
		t.Fatalf("recovery checked the destination before backend support: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("unexpected local fallback: files %v, err %v", files, err)
	}
}
