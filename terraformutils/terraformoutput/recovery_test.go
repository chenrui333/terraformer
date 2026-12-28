// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Stop after the last local rename without running Publish's deferred rollback.
// Closing the handles simulates loss of the writer and all in-memory state.
func interruptPublication(t *testing.T, bucket *BucketState, generations ...Generation) ([]*transaction, func()) {
	t.Helper()
	transactions, closeWriter := preparePublication(t, bucket, generations...)
	for _, tx := range transactions {
		if err := tx.commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	return transactions, closeWriter
}

func preparePublication(t *testing.T, bucket *BucketState, generations ...Generation) ([]*transaction, func()) {
	t.Helper()
	var transactions []*transaction
	var client io.Closer
	closed := false
	closeWriter := func() {
		t.Helper()
		if closed {
			return
		}
		closed = true
		if client != nil {
			if err := client.Close(); err != nil {
				t.Error(err)
			}
		}
		if err := closeTransactions(transactions); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(closeWriter)
	id := rand.Text()
	for _, g := range generations {
		tx, err := begin(g.Path)
		if err != nil {
			t.Fatal(err)
		}
		transactions = append(transactions, tx)
		tx.ID, tx.Path, tx.Leader = id, g.Path, generations[0].Path
		transactions[0].Paths = append(transactions[0].Paths, g.Path)
		if err := tx.prepare(t.Context(), g, bucket != nil); err != nil {
			t.Fatal(err)
		}
	}
	if bucket != nil {
		var err error
		client, err = bucket.prepare(t.Context(), transactions)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tx := range transactions {
		if err := tx.prepareJournal(); err != nil {
			t.Fatal(err)
		}
	}
	return transactions, closeWriter
}

func TestPublicationIndependentBackup(t *testing.T) {
	for _, damage := range []bool{false, true} {
		name := "held descriptor"
		if damage {
			name = "damaged backup"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
				t.Fatal(err)
			}
			before := captureFiles(t, dir, stateName, manifestName, "before.tf")
			path := filepath.Join(dir, stateName)
			var f *os.File
			if runtime.GOOS == "windows" {
				// Windows denies replacement while the target is open. Keep a
				// second name for the same file, then modify it after the rename.
				alias := filepath.Join(t.TempDir(), stateName)
				if err := os.Link(path, alias); err != nil {
					t.Fatal(err)
				}
				path = alias
			} else {
				f = openOriginal(t, path)
			}
			txs, closeWriter := interruptPublication(t, nil, testGeneration(dir, "after"))
			if f == nil {
				f = openOriginal(t, path)
			}
			if _, err := f.WriteString("corrupted through old descriptor"); err != nil {
				t.Fatal(err)
			}
			if damage {
				defer captureFiles(t, dir, stateName)()
				if err := os.WriteFile(filepath.Join(dir, backup, stateName), []byte("damage"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := txs[0].rollback(t.Context()); err == nil {
					t.Fatal("reported a successful restore from corrupt state")
				}
				return
			}
			if err := txs[0].rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
			before()
			closeWriter()
			// An interruption after undo but before cleanup must also be safe.
			if err := Recover(t.Context(), []string{dir}, nil); err != nil {
				t.Fatal(err)
			}
			before()
			assertAbsent(t, dir, "after.tf", journal)
		})
	}
}

func openOriginal(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	})
	return f
}

func TestRecoveryChecksRetainedBackupBeforeUndo(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if err := Publish(t.Context(), []Generation{testGeneration(b, "before")}, nil); err != nil {
		t.Fatal(err)
	}
	txs, closeWriter := preparePublication(t, nil, testGeneration(a, "live"), testGeneration(b, "after"))
	if err := txs[0].commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	closeWriter()
	// The second destination is still live at its old generation. Its
	// retained backup must not first be checked during destructive cleanup.
	if err := os.WriteFile(filepath.Join(b, backup, stateName), []byte("damage"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, a, "live.tf", stateName, manifestName, intentFile)()
	defer captureFiles(t, b, "before.tf", stateName, manifestName, intentFile, backup+stateName)()
	if err := Recover(t.Context(), []string{a, b}, nil); err == nil {
		t.Fatal("accepted a corrupt backup")
	}
	assertAbsent(t, a, rolledBackFile)
}

func TestRecoverInterruptedPublication(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if err := Publish(t.Context(), []Generation{testGeneration(a, "before")}, nil); err != nil {
		t.Fatal(err)
	}
	before := captureFiles(t, a, "before.tf", stateName, manifestName)
	next := []Generation{testGeneration(a, "after"), testGeneration(b, "after")}
	_, closeWriter := interruptPublication(t, nil, next...)
	live := captureFiles(t, a, "after.tf", stateName, manifestName)
	if err := Recover(t.Context(), []string{a, b}, nil); err == nil || !strings.Contains(err.Error(), "active") {
		t.Fatalf("recovery did not reject active writer: %v", err)
	}
	closeWriter()
	if err := Recover(t.Context(), []string{a}, nil); err == nil {
		t.Fatal("recovered a partial batch")
	}
	live()
	if err := Recover(t.Context(), []string{b, a}, nil); err != nil {
		t.Fatal(err)
	}
	before()
	assertAbsent(t, a, journal, "after.tf", rolledBackFile)
	assertAbsent(t, b, journal, "after.tf", stateName, manifestName)
	if err := Publish(t.Context(), next, nil); err != nil {
		t.Fatalf("retry after recovery failed: %v", err)
	}
}

func TestRecoverPreservesUnrelatedFiles(t *testing.T) {
	for _, tc := range []string{"modified", "replaced with identical bytes", "corrupt backup"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
				t.Fatal(err)
			}
			_, closeWriter := interruptPublication(t, nil, testGeneration(dir, "after"))
			closeWriter()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			path := "after.tf"
			content := []byte("user edit")
			switch tc {
			case "replaced with identical bytes":
				content, err = root.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := root.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "corrupt backup":
				path = backup + stateName
			}
			if err := root.WriteFile(path, content, 0o600); err != nil {
				t.Fatal(err)
			}
			defer captureFiles(t, dir, "after.tf", stateName, manifestName, intentFile, backup+stateName)()
			if err := Recover(t.Context(), []string{dir}, nil); err == nil {
				t.Fatal("recovered despite a conflict")
			}
		})
	}
}

func TestPublicationCommittedCleanup(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	g := testGeneration(a, "live")
	render := g.Render
	g.Render = func(stage string) ([]byte, error) {
		// A file not owned by the journal blocks cleanup after the peer is gone.
		if err := os.WriteFile(filepath.Join(a, journal, "keep"), []byte("unrelated"), 0o600); err != nil {
			t.Fatal(err)
		}
		return render(stage)
	}
	live, err := PublishBatch(t.Context(), []Generation{g, testGeneration(b, "live")}, nil)
	if e, ok := errors.AsType[*UnfinishedError](err); !live || !ok || !e.Live || e.Command() != recoverCommand(a, b) {
		t.Fatalf("live %v, %v", live, err)
	}
	assertAbsent(t, b, journal)
	for _, dir := range []string{a, b} {
		defer captureFiles(t, dir, "live.tf", stateName, manifestName)()
	}
	if err := Publish(t.Context(), []Generation{testGeneration(a, "retry")}, nil); err == nil || !strings.Contains(err.Error(), "committed and live") || !strings.HasSuffix(err.Error(), recoverCommand(a, b)) {
		t.Fatalf("wrong retry guidance: %v", err)
	}
	if err := os.Remove(filepath.Join(a, journal, "keep")); err != nil {
		t.Fatal(err)
	}
	if err := Recover(t.Context(), []string{a, b}, nil); err != nil {
		t.Fatal(err)
	}
	assertAbsent(t, a, journal, committedFile, "retry.tf")
}

func TestRecoverRejectsSymlinks(t *testing.T) {
	for _, name := range []string{lockFile, journal, intentFile, filepath.Clean(staged), filepath.Clean(backup), backup + stateName} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
				t.Fatal(err)
			}
			_, closeWriter := interruptPublication(t, nil, testGeneration(dir, "after"))
			closeWriter()
			path := filepath.Join(dir, name)
			if err := os.Rename(path, path+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Base(path)+".real", path); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			defer captureFiles(t, dir, "after.tf", stateName, manifestName, intentFile)()
			if err := Recover(t.Context(), []string{dir}, nil); err == nil {
				t.Fatalf("accepted symlink %s", name)
			}
			if got, err := os.ReadFile(filepath.Join(dir, backup, stateName)); err != nil || !bytes.Contains(got, []byte("before")) {
				t.Fatalf("backup lost: %v", err)
			}
		})
	}
}

func recoverCommand(paths ...string) string {
	if runtime.GOOS == "windows" {
		return "terraformer recover '" + strings.Join(paths, "' '") + "'"
	}
	return "terraformer recover " + strings.Join(paths, " ")
}
