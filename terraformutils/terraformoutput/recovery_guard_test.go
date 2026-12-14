// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRecoverRefusesUnpublishedReplacement(t *testing.T) {
	dir := t.TempDir()
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
		t.Fatal(err)
	}
	before := captureFiles(t, dir, "before.tf", manifestName, stateName)
	txs, stop := preparePublication(t, nil, testGeneration(dir, "after"))

	// A competing writer installs the same bytes after backup. The commit
	// links after.tf but stops before moving its staged state into place.
	state := filepath.Join(dir, stateName)
	data, err := os.ReadFile(filepath.Join(dir, staged, stateName))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := txs[0].commit(t.Context()); err == nil || !strings.Contains(err.Error(), "modified file "+stateName) {
		t.Fatalf("expected commit to stop at competing state: %v", err)
	}
	stop() // No in-process rollback.
	live := captureFiles(t, dir, stateName, "after.tf", manifestName, staged+stateName, backup+stateName, intentFile)
	if err := Recover(t.Context(), []string{dir}, nil); err == nil {
		t.Fatal("overwrote a competing writer before the publication rename")
	}
	live()
	// The operator restores the original state; undo only what remains.
	if err := os.Rename(filepath.Join(dir, backup, stateName), state); err != nil {
		t.Fatal(err)
	}
	if err := Recover(t.Context(), []string{dir}, nil); err != nil {
		t.Fatal(err)
	}
	before()
	assertAbsent(t, dir, "after.tf", journal)
}

func TestRecoverRejectsExposedJournal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX permissions")
	}
	for _, name := range []string{journal, intentFile, pendingFile, backup + stateName, committedFile} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
				t.Fatal(err)
			}
			before := captureFiles(t, dir, stateName, "before.tf", manifestName)
			txs, stop := interruptPublication(t, nil, testGeneration(dir, "after"))
			if name == committedFile {
				if err := txs[0].decide(committedFile); err != nil {
					t.Fatal(err)
				}
				defer captureFiles(t, dir, stateName, "after.tf", manifestName)()
			}
			stop()
			path := filepath.Join(dir, name)
			if name == pendingFile {
				if err := os.WriteFile(path, []byte(`{"batch":`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, info.Mode().Perm()|0o044); err != nil {
				t.Fatal(err)
			}
			live := captureFiles(t, dir, stateName, "after.tf", manifestName, intentFile, backup+stateName)
			if err := Recover(t.Context(), []string{dir}, nil); err == nil || !strings.Contains(err.Error(), "permissions") {
				t.Fatalf("expected unsafe permissions, got %v", err)
			}
			live()
			if err := os.Chmod(path, info.Mode().Perm()); err != nil {
				t.Fatal(err)
			}
			if err := Recover(t.Context(), []string{dir}, nil); err != nil {
				t.Fatal(err)
			}
			if name != committedFile {
				before()
			}
			assertAbsent(t, dir, journal, committedFile, rolledBackFile)
		})
	}
}

func TestRecoverInterruptedMemberCleanup(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	txs, closeWriter := interruptPublication(t, nil, testGeneration(a, "first"), testGeneration(b, "second"))
	if err := txs[0].decide(committedFile); err != nil {
		t.Fatal(err)
	}
	closeWriter()
	// Stop after unlinking the peer intent, just before removing its now empty directory.
	for _, path := range []string{staged, backup, intentFile} {
		if err := os.RemoveAll(filepath.Join(b, path)); err != nil {
			t.Fatal(err)
		}
	}
	defer captureFiles(t, a, "first.tf", stateName, manifestName)()
	defer captureFiles(t, b, "second.tf", stateName, manifestName)()
	if err := Recover(t.Context(), []string{b, a}, nil); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t, a, journal, committedFile)
	assertAbsent(t, b, journal)
}

func TestRecoverCleanupPreservesUnownedPayload(t *testing.T) {
	for _, path := range []string{staged + "unexpected.tf", backup + "data/keep", staged + "live.tf"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			txs, closeWriter := interruptPublication(t, nil, testGeneration(dir, "live"))
			if err := txs[0].decide(committedFile); err != nil {
				t.Fatal(err)
			}
			closeWriter()
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, path)), 0o700); err != nil {
				t.Fatal(err)
			}
			if path == staged+"live.tf" {
				if err := os.Remove(filepath.Join(dir, path)); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, path), []byte("unrelated"), 0o600); err != nil {
				t.Fatal(err)
			}
			defer captureFiles(t, dir, "live.tf", stateName, manifestName)()
			if err := Recover(t.Context(), []string{dir}, nil); err == nil {
				t.Fatal("discarded unowned journal contents")
			}
			if got, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(got) != "unrelated" {
				t.Fatalf("lost unrelated file: %v", err)
			}
			if err := os.Remove(filepath.Join(dir, path)); err != nil {
				t.Fatal(err)
			}
			if err := Recover(t.Context(), []string{dir}, nil); err != nil {
				t.Fatal(err)
			}
			assertAbsent(t, dir, journal, committedFile)
		})
	}
}

func TestRecoverChecksManifestOwnership(t *testing.T) {
	dir := t.TempDir()
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
		t.Fatal(err)
	}
	txs, closeWriter := interruptPublication(t, nil, testGeneration(dir, "after"))
	// Both hashes agree with the bytes on disk, but neither generation owns this file.
	for path, data := range map[string]string{"user.tf": "keep", backup + "user.tf": "wrong"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	txs[0].Old.Files["user.tf"] = digest([]byte("wrong"))
	txs[0].Next.Files["user.tf"] = digest([]byte("keep"))
	if err := txs[0].save(); err != nil {
		t.Fatal(err)
	}
	closeWriter()
	defer captureFiles(t, dir, "user.tf", "after.tf", stateName, manifestName, intentFile)()
	if err := Recover(t.Context(), []string{dir}, nil); err == nil {
		t.Error("accepted manifest entries not present in the recorded generation")
	}
}

func TestRecoverCommittedLiveEdit(t *testing.T) {
	dir := t.TempDir()
	txs, closeWriter := interruptPublication(t, nil, testGeneration(dir, "live"))
	if err := txs[0].decide(committedFile); err != nil {
		t.Fatal(err)
	}
	closeWriter()
	// An in-place edit also changes the staged hard link. Dropping only the
	// journal's link is safe and must not revert or block the live edit.
	if err := os.WriteFile(filepath.Join(dir, "live.tf"), []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, dir, "live.tf", stateName, manifestName)()
	if err := Recover(t.Context(), []string{dir}, nil); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t, dir, committedFile, journal)
}

func generationWithData(dir string) Generation {
	g := testGeneration(dir, "live")
	render := g.Render
	g.Render = func(stage string) ([]byte, error) {
		if err := os.Mkdir(filepath.Join(stage, "data"), 0o700); err != nil {
			return nil, err
		}
		if err := PrintFile(filepath.Join(stage, "data", "value"), []byte("keep")); err != nil {
			return nil, err
		}
		return render(stage)
	}
	return g
}

func TestRecoverRetiredData(t *testing.T) {
	dir := t.TempDir()
	if err := Publish(t.Context(), []Generation{generationWithData(dir)}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "other"), []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := captureFiles(t, dir, "data/value", "data/other", "live.tf", stateName, manifestName)
	_, closeWriter := interruptPublication(t, nil, testGeneration(dir, "after"))
	closeWriter()
	assertAbsent(t, dir, "data/value") // Retired by the interrupted publication.
	if err := Recover(t.Context(), []string{dir}, nil); err != nil {
		t.Fatal(err)
	}
	before() // Recovery must restore the retired data along with the old state.
	assertAbsent(t, dir, "after.tf", journal)
}

func TestRollbackRefusesRedirectedData(t *testing.T) {
	dir := t.TempDir()
	txs, _ := interruptPublication(t, nil, generationWithData(dir))
	path := filepath.Join(dir, "data")
	if err := os.Rename(path, filepath.Join(dir, "other")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	defer captureFiles(t, dir, "other/value", "live.tf", manifestName, stateName)()
	if err := txs[0].rollback(t.Context()); err == nil {
		t.Error("followed a redirected data directory during rollback")
	}
}
