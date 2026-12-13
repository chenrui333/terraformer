// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublicationPreservesUnexpectedRecord(t *testing.T) {
	for _, record := range []string{intentFile, pendingFile} {
		t.Run(record, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, record)
			g := testGeneration(dir, "live")
			render := g.Render
			g.Render = func(stage string) ([]byte, error) {
				if err := os.WriteFile(path, []byte("unrelated"), 0o600); err != nil {
					t.Fatal(err)
				}
				return render(stage)
			}
			if err := Publish(t.Context(), []Generation{g}, nil); err == nil {
				t.Error("published despite a competing record")
			}
			assertAbsent(t, dir, "live.tf", manifestName, stateName)
			if got, err := os.ReadFile(path); err != nil || string(got) != "unrelated" {
				t.Fatalf("destroyed competing record: %v", err)
			}
		})
	}
}

func TestRecoverInterruptedIntentUpdate(t *testing.T) {
	dir := t.TempDir()
	_, closeWriter := interruptPublication(t, nil, testGeneration(dir, "live"))
	closeWriter()
	// A failed update can leave partial bytes alongside the last complete intent.
	if err := os.WriteFile(filepath.Join(dir, pendingFile), []byte(`{"batch":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Recover(t.Context(), []string{dir}, nil); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t, dir, "live.tf", manifestName, stateName, journal)
}
