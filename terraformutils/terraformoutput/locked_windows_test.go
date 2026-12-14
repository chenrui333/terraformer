// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublicationLockedState(t *testing.T) {
	dir := t.TempDir()
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
		t.Fatal(err)
	}
	before := captureFiles(t, dir, stateName, manifestName, "before.tf")
	f, err := os.Open(filepath.Join(dir, stateName))
	if err != nil {
		t.Fatal(err)
	}
	next := []Generation{testGeneration(dir, "after")}
	publishErr := Publish(t.Context(), next, nil)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if publishErr == nil {
		t.Fatal("replaced state held by a non-delete-sharing reader")
	}
	before()
	assertAbsent(t, dir, "after.tf", journal)
	if err := Publish(t.Context(), next, nil); err != nil {
		t.Fatalf("could not retry after releasing the reader: %v", err)
	}
}
