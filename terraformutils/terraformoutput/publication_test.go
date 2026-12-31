// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestStateStreamRejectsInvalidTail(t *testing.T) {
	for _, tail := range []string{`,`, `} {}`, `,"RESOURCES":[]}`, `,"outputs":false}`,
		`,"RESOURCES":[{"type":"test_item","name":"next"}]}`, `,"version":4}`, `,"outputs":{},"outputs":{}}`} {
		dir := t.TempDir()
		if err := Publish(t.Context(), []Generation{testGeneration(dir, "old")}, nil); err != nil {
			t.Fatal(err)
		}
		check := captureFiles(t, dir, "old.tf", stateName, manifestName)
		next := testGeneration(dir, "next")
		render := next.Render
		next.Render = func(stage string) ([]byte, error) {
			state, err := render(stage)
			return append(state[:len(state)-1], tail...), err
		}
		if err := Publish(t.Context(), []Generation{next}, nil); err == nil {
			t.Errorf("published invalid state tail %q", tail)
		}
		check()
		assertAbsent(t, dir, "next.tf", journal)
	}
}

func TestReplayRejectsMetadataInLaterInstance(t *testing.T) {
	for _, field := range []string{`"private":"YWJj"`, `"identity":{}`, `"identity_schema_version":0`} {
		dir := t.TempDir()
		g := Generation{Path: dir, Owner: "scope", Counts: map[string]int{"items": 2}}
		g.Render = func(stage string) ([]byte, error) {
			config := "resource \"item\" \"first\" {}\nresource \"item\" \"last\" {}\n"
			state := `{"version":4,"resources":[
				{"type":"item","name":"first","instances":[{"attributes":{"private":"ordinary"}}]},
				{"type":"item","name":"last","instances":[{},{` + field + `}]}]}`
			return []byte(state), PrintFile(filepath.Join(stage, "items.tf"), []byte(config))
		}
		if err := Publish(t.Context(), []Generation{g}, nil); err != nil {
			t.Fatal(err)
		}
		check := captureFiles(t, dir, "items.tf", stateName, manifestName)
		field = `"attributes":{}`
		g.Replay = true
		if err := Publish(t.Context(), []Generation{g}, nil); err == nil || !strings.Contains(err.Error(), "direct import") {
			t.Fatalf("did not refuse provider metadata loss: %v", err)
		}
		check()
		assertAbsent(t, dir, journal)
	}
}

func TestReplayStatePreservesMetadataDecodeFailure(t *testing.T) {
	dir := t.TempDir()
	before := testGeneration(dir, "before")
	render := before.Render
	before.Render = func(stage string) ([]byte, error) {
		_, err := render(stage)
		return []byte(`{"version":4,"resources":[{"type":"test_item","name":"before","instances":[{"private":true}]}]}`), err
	}
	if err := Publish(t.Context(), []Generation{before}, nil); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, dir, "before.tf", stateName, manifestName)()
	after := testGeneration(dir, "after")
	after.Replay = true
	err := Publish(t.Context(), []Generation{after}, nil)
	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
		t.Fatalf("expected the prior state's metadata decode error, got %v", err)
	}
	assertAbsent(t, dir, "after.tf", journal)
}

func TestPublicationUnchangedLocalBatch(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	batch := []Generation{testGeneration(a, "before"), testGeneration(b, "before")}
	publish := func() {
		t.Helper()
		if err := Publish(t.Context(), batch, nil); err != nil {
			t.Fatal(err)
		}
	}
	publish()
	path := filepath.Join(a, stateName)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	publish()
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatalf("unchanged replay replaced state: %v", err)
	}
	for _, dir := range []string{a, b} {
		assertAbsent(t, dir, journal, committedFile, rolledBackFile)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	// Windows may reject replacement of a read-only file. Never report
	// successful reuse while leaving it read-only.
	if err := Publish(t.Context(), batch, nil); err == nil {
		if info, err := os.Stat(path); err != nil || info.Mode()&0o200 == 0 {
			t.Fatalf("read-only output was accepted without repair: %v", err)
		}
	} else {
		if runtime.GOOS != "windows" || !errors.Is(err, os.ErrPermission) {
			t.Fatalf("unexpected read-only replacement failure: %v", err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	batch[1] = testGeneration(b, "after")
	publish()
	assertAbsent(t, b, "before.tf")
	if err := os.WriteFile(filepath.Join(b, "after.tf"), []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Publish(t.Context(), batch, nil); err == nil {
		t.Fatal("unchanged manifest concealed a modified live file")
	}
}

func TestPublicationMissingStagedFile(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if err := Publish(t.Context(), []Generation{testGeneration(a, "before")}, nil); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, a, "before.tf", stateName, manifestName)()
	last := testGeneration(b, "last")
	render := last.Render
	last.Render = func(stage string) ([]byte, error) {
		if err := os.Remove(filepath.Join(a, staged, stateName)); err != nil {
			t.Fatal(err)
		}
		return render(stage)
	}
	if err := Publish(t.Context(), []Generation{testGeneration(a, "after"), last}, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected missing state error, got %v", err)
	}
	assertAbsent(t, a, "after.tf", journal)
	assertAbsent(t, b, "last.tf", journal)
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
			// Corrupt a staged source after validation so sync succeeds but
			// the second destination fails its mid-commit digest check.
			last := testGeneration(t.TempDir(), "last")
			render := last.Render
			last.Render = func(stage string) ([]byte, error) {
				if err := os.WriteFile(filepath.Join(b, staged, failedFile), []byte("changed"), 0o600); err != nil {
					t.Fatal(err)
				}
				return render(stage)
			}
			err := Publish(t.Context(), []Generation{testGeneration(a, "after"), testGeneration(b, "after"), last}, nil)
			if err == nil || !strings.Contains(err.Error(), "refusing to replace modified file "+staged+failedFile) {
				t.Fatalf("expected late digest error, got %v", err)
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

// Without --strict, only the publication finds an edited file. The error must
// name the folder, and the file of the user instead of the copy in the journal.
func TestPublicationNamesTheEditedFolder(t *testing.T) {
	generations := func(paths []string, value string) []Generation {
		all := batch(paths, value)
		for i := range all {
			render := all[i].Render
			all[i].Render = func(stage string) ([]byte, error) {
				if err := PrintFile(filepath.Join(stage, "constant.tf"), []byte("locals {}\n")); err != nil {
					return nil, err
				}
				return render(stage)
			}
		}
		return all
	}
	for _, value := range []string{"before", "after"} { // the same output, and a new one
		for _, name := range []string{stateName, "constant.tf", "same.tf", "before.tf", "data/value"} {
			for edited := range 2 {
				for _, deleted := range []bool{false, true} {
					paths := stagedPaths(t, 2, false)
					if err := Publish(t.Context(), generations(paths, "before"), nil); err != nil {
						t.Fatal(err)
					}
					file, want := filepath.Join(paths[edited], name), "refusing to replace modified file "+name
					err := os.WriteFile(file, []byte("# mine\n"), 0o600)
					if deleted {
						err, want = os.Remove(file), filepath.Base(name)
					}
					if err != nil {
						t.Fatal(err)
					}
					live := captureLive(t, paths)
					err = Publish(t.Context(), generations(paths, value), nil)
					if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), paths[edited]) ||
						strings.Contains(err.Error(), paths[1-edited]) || strings.Contains(err.Error(), journal) {
						t.Errorf("%s in folder %d, deleted=%v, new output %q: %v", name, edited, deleted, value, err)
					}
					live()
					if hasJournal(paths) {
						t.Error("left a journal")
					}
				}
			}
		}
	}
}
