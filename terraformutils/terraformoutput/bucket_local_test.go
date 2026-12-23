//go:build tfm_local

// SPDX-License-Identifier: Apache-2.0
package terraformoutput

import (
	"encoding/json"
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

func TestLocalOnlyPreservesRemoteJournalWithoutBucketFlag(t *testing.T) {
	for _, phase := range []string{"staged", "committed"} {
		t.Run(phase, func(t *testing.T) {
			dir := t.TempDir()
			tx, err := begin(dir)
			if err != nil {
				t.Fatal(err)
			}
			tx.ID, tx.Path, tx.Leader, tx.Paths = "batch", dir, dir, []string{dir}
			if err := tx.prepare(t.Context(), testGeneration(dir, "next"), true); err != nil {
				t.Fatal(err)
			}
			files := []string{staged + manifestName, staged + stateName}
			if phase == "committed" {
				tx.Remote = &remoteState{json.RawMessage(`{"bucket":"example","attempt":"done","written_generation":1}`)}
				if err := tx.prepareJournal(); err != nil {
					t.Fatal(err)
				}
				if err := tx.decide(committedFile); err != nil {
					t.Fatal(err)
				}
				files = append(files, committedFile)
			}
			if err := tx.close(); err != nil {
				t.Fatal(err)
			}
			defer captureFiles(t, dir, files...)()
			if err := Recover(t.Context(), []string{dir}, nil); !errors.Is(err, errLocalOnly) {
				t.Fatalf("expected refusal before cleanup, got %v", err)
			}
		})
	}
}
