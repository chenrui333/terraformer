// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

func TestPublicationPreservesEmptyJournal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, journal)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	err := Publish(t.Context(), []Generation{testGeneration(dir, "next")}, nil)
	if err == nil || !strings.Contains(err.Error(), "inspect the journal manually") {
		t.Fatalf("expected manual inspection guidance, got %v", err)
	}
	if entries, err := os.ReadDir(path); err != nil || len(entries) != 0 {
		t.Fatalf("changed existing journal: %v, %v", entries, err)
	}
	assertAbsent(t, dir, "next.tf", stateName, manifestName)
}

func TestRecoverPreservesUnexpectedPending(t *testing.T) {
	for _, tc := range []string{"unrelated bytes", "other batch", "other destination", "committed"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			txs, closeWriter := interruptPublication(t, nil, testGeneration(dir, "live"))
			record := txs[0].intent
			if tc == "committed" {
				if err := txs[0].decide(committedFile); err != nil {
					t.Fatal(err)
				}
				defer captureFiles(t, dir, committedFile)()
			}
			closeWriter()
			if tc == "other destination" {
				record.Path += "-other"
			} else {
				record.ID += "-other"
			}
			data, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if tc == "unrelated bytes" {
				data = []byte("unrelated")
			}
			if err := os.WriteFile(filepath.Join(dir, pendingFile), data, 0o600); err != nil {
				t.Fatal(err)
			}
			defer captureFiles(t, dir, "live.tf", stateName, manifestName, intentFile, pendingFile)()
			err = Recover(t.Context(), []string{dir}, nil)
			if err == nil || !strings.Contains(err.Error(), "pending publication record") {
				t.Errorf("expected pending record conflict, got %v", err)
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
