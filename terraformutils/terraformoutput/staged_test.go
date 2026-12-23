// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type stagedCrash struct {
	name     string
	prepared int // Destinations staged in full.
	recorded int // Peer intents installed, from the last destination.
	damage   func(t *testing.T, tx *transaction)
}

// Each step leaves the disk as it would be if the process stopped there.
// All of them come before the leader's intent, so none can change live files.
var stagedCrashes = []stagedCrash{
	{name: "reserved", damage: func(*testing.T, *transaction) {}},
	{name: "rendering", damage: func(t *testing.T, tx *transaction) {
		for _, dir := range []string{staged, backup, staged + "data"} {
			if err := tx.root.Mkdir(strings.TrimSuffix(dir, "/"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		writeJournal(t, tx, staged+"data/value", "ke")
		writeJournal(t, tx, staged+"after.tf", `resource "test`)
	}},
	{name: "partial manifest", damage: func(t *testing.T, tx *transaction) {
		if err := tx.root.Mkdir(filepath.Clean(staged), 0o700); err != nil {
			t.Fatal(err)
		}
		writeJournal(t, tx, staged+stateName, "")
		writeJournal(t, tx, staged+manifestName, `{"version": 1,`)
	}},
	{name: "first staged", prepared: 1},
	{name: "all staged", prepared: 2},
	{name: "power loss", prepared: 2, damage: func(t *testing.T, tx *transaction) {
		writeJournal(t, tx, staged+stateName, "")
	}},
	{name: "partial backup", prepared: 2, damage: func(t *testing.T, tx *transaction) {
		if data, err := tx.root.ReadFile("same.tf"); err == nil {
			writeJournal(t, tx, backup+"same.tf", string(data[:len(data)/2]))
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}},
	{name: "partial record", prepared: 2, damage: func(t *testing.T, tx *transaction) {
		writeJournal(t, tx, pendingFile, `{"batch":"ABC","leader":"`)
	}},
	{name: "complete record", prepared: 2, damage: func(t *testing.T, tx *transaction) {
		data, err := json.Marshal(tx.intent)
		if err != nil {
			t.Fatal(err)
		}
		writeJournal(t, tx, pendingFile, string(data)+"\n")
	}},
	{name: "peer recorded", prepared: 2, recorded: 1},
	{name: "peer recorded and leader partial", prepared: 2, recorded: 1, damage: func(t *testing.T, tx *transaction) {
		writeJournal(t, tx, pendingFile, "")
	}},
}

func writeJournal(t *testing.T, tx *transaction, name, data string) {
	t.Helper()
	if err := tx.root.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Keep one configuration name across generations so that it needs a backup.
func stagedGeneration(dir, value string) Generation {
	g := testGeneration(dir, value)
	render := g.Render
	g.Render = func(stage string) ([]byte, error) {
		if err := os.Mkdir(filepath.Join(stage, "data"), 0o700); err != nil {
			return nil, err
		}
		for name, content := range map[string]string{"data/value": value, "same.tf": "locals {\n  value = \"" + value + "\"\n}\n"} {
			if err := PrintFile(filepath.Join(stage, name), []byte(content)); err != nil {
				return nil, err
			}
		}
		return render(stage)
	}
	return g
}

func crashStaging(t *testing.T, paths []string, crash string) {
	t.Helper()
	step := stagedCrashes[slices.IndexFunc(stagedCrashes, func(s stagedCrash) bool { return s.name == crash })]
	var transactions []*transaction
	id := rand.Text()
	for i, path := range paths {
		if i > 0 && i >= step.prepared {
			break
		}
		tx, err := begin(path)
		if err != nil {
			t.Fatal(err)
		}
		transactions = append(transactions, tx)
		tx.ID, tx.Leader, tx.Path = id, paths[0], path
		if i < step.prepared {
			if err := tx.prepare(t.Context(), stagedGeneration(path, "after"), false); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := len(transactions) - 1; i > 0 && len(transactions)-i <= step.recorded; i-- {
		if err := transactions[i].prepareJournal(); err != nil {
			t.Fatal(err)
		}
	}
	if step.damage != nil {
		step.damage(t, transactions[0])
	}
	if err := closeTransactions(transactions); err != nil {
		t.Fatal(err)
	}
}

// Record the entire destination apart from the lock and journal.
func captureLive(t *testing.T, paths []string) func() {
	t.Helper()
	snapshot := func() map[string]string {
		files := make(map[string]string)
		for _, path := range paths {
			root, err := os.OpenRoot(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if entry.Name() == journal {
					return fs.SkipDir
				}
				if entry.IsDir() || entry.Name() == lockFile {
					return nil
				}
				data, err := root.ReadFile(name)
				files[filepath.Join(path, name)] = string(data)
				return err
			})
			err = errors.Join(err, root.Close())
			if err != nil {
				t.Fatal(err)
			}
		}
		return files
	}
	before := snapshot()
	return func() {
		t.Helper()
		after := snapshot()
		if len(after) != len(before) {
			t.Errorf("live files changed: had %d, got %d", len(before), len(after))
		}
		for name, data := range before {
			if got, ok := after[name]; !ok || got != data {
				t.Errorf("live file changed: %s", name)
			}
		}
	}
}

func stagedPaths(t *testing.T, count int, existing bool) []string {
	t.Helper()
	paths := []string{filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")}[:count]
	if existing {
		for _, path := range paths {
			if err := Publish(t.Context(), []Generation{stagedGeneration(path, "before")}, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	return paths
}

func checkStagedRecovery(t *testing.T, paths []string, live func()) {
	t.Helper()
	live()
	var next []Generation
	for _, path := range paths {
		assertAbsent(t, path, journal, committedFile, rolledBackFile)
		next = append(next, stagedGeneration(path, "after"))
	}
	if err := Publish(t.Context(), next, nil); err != nil {
		t.Fatalf("import after recovery failed: %v", err)
	}
}

func TestRecoverStagedCrash(t *testing.T) {
	for _, step := range stagedCrashes {
		for count := 1; count <= 2; count++ {
			if count == 1 && step.recorded > 0 {
				continue // The only intent is the leader's.
			}
			for _, existing := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/destinations=%d,existing=%v", step.name, count, existing), func(t *testing.T) {
					t.Parallel()
					paths := stagedPaths(t, count, existing)
					live := captureLive(t, paths)
					crashStaging(t, paths, step.name)
					live()
					err := Publish(t.Context(), []Generation{stagedGeneration(paths[0], "after")}, nil)
					if err == nil || !strings.Contains(err.Error(), "terraformer recover") {
						t.Fatalf("import did not direct the operator to recovery: %v", err)
					}
					if err := Recover(t.Context(), paths, nil); err != nil {
						t.Fatal(err)
					}
					checkStagedRecovery(t, paths, live)
				})
			}
		}
	}
}

// Stop after every single removal in turn, then start recovery again.
func TestRecoverStagedInterrupted(t *testing.T) {
	for _, crash := range []string{"rendering", "partial backup", "peer recorded and leader partial"} {
		t.Run(crash, func(t *testing.T) {
			t.Parallel()
			paths := stagedPaths(t, 2, true)
			live := captureLive(t, paths)
			for stop, done := 0, false; !done; stop++ {
				crashStaging(t, paths, crash)
				var transactions []*transaction
				removed := 0
				done = true
				for _, path := range slices.Backward(paths) { // Leader last.
					if neverReserved(path) {
						continue
					}
					tx, err := reserve(path, false)
					if err != nil {
						t.Fatal(err)
					}
					transactions = append(transactions, tx)
					tx.recovering, tx.scratch = true, make([]byte, 1024)
					if err := errors.Join(tx.load(), tx.checkStaged()); err != nil {
						t.Fatal(err)
					}
					for _, entry := range tx.payload {
						if removed == stop {
							done = false
							break
						}
						if err := tx.removeRecord(entry.name, entry.info); err != nil {
							t.Fatal(err)
						}
						removed++
					}
				}
				if err := closeTransactions(transactions); err != nil {
					t.Fatal(err)
				}
				if err := Recover(t.Context(), paths, nil); err != nil && !done {
					t.Fatalf("recovery did not converge after %d removals: %v", stop, err)
				}
				live()
				for _, path := range paths {
					assertAbsent(t, path, journal)
				}
			}
			checkStagedRecovery(t, paths, live)
		})
	}
}

func TestRecoverStagedRefusesForeignFiles(t *testing.T) {
	for _, name := range []string{
		journal + "/notes", staged + "notes.txt", staged + "foreign.tf", staged + "data/foreign", staged + "sub/main.tf",
		backup + "foreign.tf", backup + "same.tf", pendingFile,
	} {
		for target := range 2 {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				paths := stagedPaths(t, 2, true)
				live := captureLive(t, paths)
				crashStaging(t, paths, "all staged")
				path := filepath.Join(paths[target], name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("unrelated"), 0o600); err != nil {
					t.Fatal(err)
				}
				// Neither destination may lose anything on refusal.
				kept := []func(){captureFiles(t, paths[target], name)}
				for _, dir := range paths {
					kept = append(kept, captureFiles(t, dir, staged+"after.tf", staged+stateName, staged+manifestName, staged+"data/value"))
				}
				if err := Recover(t.Context(), paths, nil); err == nil {
					t.Fatal("discarded a file that staging did not write")
				}
				live()
				for _, check := range kept {
					check()
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if filepath.Base(filepath.Dir(path)) == "sub" {
					if err := os.Remove(filepath.Dir(path)); err != nil {
						t.Fatal(err)
					}
				}
				if err := Recover(t.Context(), paths, nil); err != nil {
					t.Fatal(err)
				}
				checkStagedRecovery(t, paths, live)
			})
		}
	}
}

func TestRecoverStagedRefusesSymlink(t *testing.T) {
	paths := stagedPaths(t, 1, false)
	crashStaging(t, paths, "all staged")
	outside := filepath.Join(t.TempDir(), "outside.tf")
	if err := os.WriteFile(outside, []byte("unrelated"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(paths[0], staged, "after.tf")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := Recover(t.Context(), paths, nil); err == nil {
		t.Fatal("discarded a symlink")
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatal(err)
	}
}

// A missing leader intent proves nothing if someone deleted it. The remaining
// files must still show that publication had started.
func TestRecoverStagedRefusesDeletedIntent(t *testing.T) {
	for name, tc := range map[string]struct {
		old  func(string) Generation
		next func(string) Generation
	}{
		"new files":      {next: func(dir string) Generation { return testGeneration(dir, "after") }},
		"replaced files": {old: func(dir string) Generation { return stagedGeneration(dir, "before") }, next: func(dir string) Generation { return stagedGeneration(dir, "after") }},
	} {
		t.Run(name, func(t *testing.T) {
			paths := []string{t.TempDir(), t.TempDir()}
			var next []Generation
			for _, path := range paths {
				if tc.old != nil {
					if err := Publish(t.Context(), []Generation{tc.old(path)}, nil); err != nil {
						t.Fatal(err)
					}
				}
				next = append(next, tc.next(path))
			}
			_, closeWriter := interruptPublication(t, nil, next...)
			closeWriter()
			if err := os.Remove(filepath.Join(paths[0], intentFile)); err != nil {
				t.Fatal(err)
			}
			live := captureLive(t, paths)
			evidence := []string{staged + "after.tf"}
			if tc.old != nil {
				evidence = append(evidence, backup+stateName, backup+"same.tf", backup+manifestName)
			}
			for _, path := range paths {
				defer captureFiles(t, path, evidence...)()
			}
			if err := Recover(t.Context(), paths, nil); err == nil {
				t.Fatal("discarded the only record of a started publication")
			}
			live()
		})
	}
}

func TestRecoverStagedRequiresLeaderAndReservation(t *testing.T) {
	paths := stagedPaths(t, 2, true)
	crashStaging(t, paths, "peer recorded")
	live := captureLive(t, paths)
	for _, incomplete := range [][]string{{paths[1]}, {paths[1], filepath.Join(t.TempDir(), "mistyped")}} {
		if err := Recover(t.Context(), incomplete, nil); !errors.Is(err, errIncompleteBatch) {
			t.Fatalf("accepted a peer without its leader: %v", err)
		}
	}
	for _, path := range paths {
		held, err := reserve(path, false)
		if err != nil {
			t.Fatal(err)
		}
		err = Recover(t.Context(), paths, nil)
		if closeErr := held.close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err == nil || !strings.Contains(err.Error(), "active") {
			t.Fatalf("recovered a destination reserved by another process: %v", err)
		}
	}
	for _, path := range paths {
		if _, err := os.Stat(filepath.Join(path, staged, manifestName)); err != nil {
			t.Fatalf("a refused recovery removed staged output: %v", err)
		}
	}
	if err := Recover(t.Context(), []string{paths[1], paths[0]}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Recover(t.Context(), paths, nil); err == nil || !strings.Contains(err.Error(), "no interrupted publication") {
		t.Fatalf("reported recovery of clean output: %v", err)
	}
	checkStagedRecovery(t, paths, live)
}

// Omitting one peer can leave it with an intent after its leader is clean.
func TestRecoverStagedOmittedPeer(t *testing.T) {
	paths := stagedPaths(t, 2, true)
	live := captureLive(t, paths)
	crashStaging(t, paths, "peer recorded")
	for _, request := range [][]string{paths[:1], paths} {
		if err := Recover(t.Context(), request, nil); err != nil {
			t.Fatal(err)
		}
	}
	checkStagedRecovery(t, paths, live)
}

func TestMkdirAllUnreadableParent(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires enforced POSIX permissions")
	}
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o300); err != nil {
		t.Fatal(err)
	}
	err := MkdirAll(filepath.Join(parent, "a", "b"))
	if chmodErr := os.Chmod(parent, 0o700); chmodErr != nil {
		t.Fatal(chmodErr)
	}
	if err != nil {
		t.Fatalf("refused a writable parent: %v", err)
	}
}

func TestMkdirAll(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a", "b", "c")
	for range 2 {
		if err := MkdirAll(path); err != nil {
			t.Fatal(err)
		}
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o700) {
		t.Fatalf("unexpected directory: %v, %v", info, err)
	}
	if err := SyncDir(path); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, filepath.Join(file, "child")} {
		if err := MkdirAll(path); err == nil {
			t.Errorf("created a directory at or below a file: %s", path)
		}
	}
	if err := SyncDir(filepath.Join(root, "missing")); err == nil && runtime.GOOS != "windows" {
		t.Error("ignored a directory that could not be synced")
	}
}
