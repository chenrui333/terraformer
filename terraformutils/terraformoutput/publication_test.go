// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func testGeneration(dir, name string) Generation {
	return Generation{
		Path: dir, Owner: "scope", Counts: map[string]int{"items": 1},
		Render: func(stage string) ([]byte, error) {
			config := fmt.Sprintf(`resource "test_item" %q {}`, name)
			state := fmt.Sprintf(`{"version":4,"resources":[{"type":"test_item","name":%q}]}`, name)
			return []byte(state), PrintFile(filepath.Join(stage, name+".tf"), []byte(config))
		},
	}
}

func captureFiles(t *testing.T, dir string, names ...string) func() {
	t.Helper()
	before := make(map[string][]byte)
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = data
	}
	return func() {
		t.Helper()
		for name, data := range before {
			if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(got, data) {
				t.Errorf("%s lost or changed: %v", name, err)
			}
		}
	}
}

func assertAbsent(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("unexpected file %s: %v", name, err)
		}
	}
}

func TestPublicationRollsBackEveryService(t *testing.T) {
	for _, failedFile := range []string{"after.tf", stateName, manifestName} {
		t.Run(failedFile, func(t *testing.T) {
			a, b := t.TempDir(), t.TempDir()
			if err := Publish(t.Context(), []Generation{testGeneration(a, "before"), testGeneration(b, "before")}, nil); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{a, b} {
				defer captureFiles(t, dir, "before.tf", stateName, manifestName)()
			}
			// Remove a staged source after preflight so the second destination
			// fails mid-commit, including after its obsolete file was retired.
			last := testGeneration(t.TempDir(), "last")
			render := last.Render
			last.Render = func(stage string) ([]byte, error) {
				if err := os.Remove(filepath.Join(b, staged, failedFile)); err != nil {
					t.Fatal(err)
				}
				return render(stage)
			}
			err := Publish(t.Context(), []Generation{testGeneration(a, "after"), testGeneration(b, "after"), last}, nil)
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected late missing-file error, got %v", err)
			}
			for _, dir := range []string{a, b, last.Path} {
				assertAbsent(t, dir, "after.tf", "last.tf", journal)
			}
		})
	}
}

func TestPublicationPreservesUserChanges(t *testing.T) {
	for _, name := range []string{"after.tf", "before.tf", stateName, manifestName, "data/record.json"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, "data"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte("user changes"), 0o600); err != nil {
				t.Fatal(err)
			}
			defer captureFiles(t, dir, name, "before.tf", stateName, manifestName)()
			next := testGeneration(dir, "after")
			render := next.Render
			next.Render = func(stage string) ([]byte, error) {
				if err := os.Mkdir(filepath.Join(stage, "data"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := PrintFile(filepath.Join(stage, "data/record.json"), []byte("{}")); err != nil {
					t.Fatal(err)
				}
				return render(stage)
			}
			if err := Publish(t.Context(), []Generation{next}, nil); err == nil {
				t.Fatal("replaced user changes")
			}
			assertAbsent(t, dir, journal)
		})
	}
}

func TestPublicationRejectsMismatchedOrInvalidProducts(t *testing.T) {
	for name, content := range map[string]string{
		"syntax":     `resource "test_item" "next" {`,
		"labels":     `resource "test_item" {}`,
		"address":    `resource "test_item" "other" {}`,
		"missing":    `provider "test" {}`,
		"extra":      "resource \"test_item\" \"next\" {}\noutput \"extra\" {}",
		"duplicates": "resource \"test_item\" \"next\" {}\nresource \"test_item\" \"next\" {}",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			g := testGeneration(dir, "next")
			g.Render = func(stage string) ([]byte, error) {
				return []byte(`{"version":4,"resources":[{"type":"test_item","name":"next"}]}`), PrintFile(filepath.Join(stage, "next.tf"), []byte(content))
			}
			if err := Publish(t.Context(), []Generation{g}, nil); err == nil {
				t.Fatal("published invalid configuration")
			}
			assertAbsent(t, dir, "next.tf", stateName, manifestName, journal)
		})
	}
}

func TestPublicationRespectsOwnershipAndJournal(t *testing.T) {
	dir := t.TempDir()
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, dir, "before.tf", stateName, manifestName)()
	next := testGeneration(dir, "after")
	next.Owner = "different"
	if err := Publish(t.Context(), []Generation{next}, nil); err == nil {
		t.Fatal("replaced another scope's output")
	}
	if err := os.Mkdir(filepath.Join(dir, journal), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, journal, "recovery"), []byte("recover"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, dir, journal+"/recovery")()
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "after")}, nil); err == nil {
		t.Fatal("reused an existing journal")
	}
}

func TestPublicationCancellationStopsCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	g := testGeneration(dir, "next")
	render := g.Render
	g.Render = func(stage string) ([]byte, error) {
		cancel()
		return render(stage)
	}
	if err := Publish(ctx, []Generation{g}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled import: %v", err)
	}
	assertAbsent(t, dir, "next.tf", stateName, manifestName, journal)
}
