// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestInspectWritableFolders(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires enforced POSIX permissions")
	}
	dir := t.TempDir()
	existing, missing := filepath.Join(dir, "existing"), filepath.Join(dir, "a", "b")
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect([]string{existing, missing}, nil); err != nil {
		t.Fatal(err)
	}
	if files := directory(t, dir); len(files) != 1 || len(directory(t, existing)) != 0 {
		t.Errorf("left %v", files)
	}
	if err := os.Chmod(existing, 0o500); err != nil { // #nosec G302 -- read-only for the test
		t.Fatal(err)
	}
	if _, err := Inspect([]string{missing, existing}, nil); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), existing) {
		t.Errorf("read-only folder: %v", err)
	}
	if _, err := Inspect([]string{filepath.Join(existing, "new")}, nil); !errors.Is(err, os.ErrPermission) {
		t.Errorf("read-only parent: %v", err)
	}
}

func TestInspectActiveWriter(t *testing.T) {
	paths := []string{t.TempDir()}
	tx, err := begin(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(paths, nil); err == nil || !strings.Contains(err.Error(), "already active") {
		t.Errorf("got %v", err)
	}
	if err := errors.Join(tx.root.Remove(journal), tx.close()); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(paths, nil); err != nil {
		t.Errorf("a finished writer still blocks: %v", err)
	}
}

// Two imports that overlap only in discovery never hold the lock together. The
// later one must not replace what it has not seen.
func TestPublicationKeepsConcurrentOutput(t *testing.T) {
	for _, existing := range []bool{false, true} {
		paths := stagedPaths(t, 2, existing)
		since := func() func(value string) []Generation {
			folders, err := Inspect(paths, nil)
			if err != nil {
				t.Fatal(err)
			}
			return func(value string) []Generation {
				generations := batch(paths, value)
				for i := range generations {
					folder := folders[paths[i]]
					generations[i].Since = &folder
				}
				return generations
			}
		}
		slow, same, fast := since(), since(), since()
		if err := Publish(t.Context(), fast("fast"), nil); err != nil {
			t.Fatal(err)
		}
		live := generated(t, paths)
		if err := Publish(t.Context(), slow("slow"), nil); err == nil || !strings.Contains(err.Error(), "another import changed the output") {
			t.Errorf("existing=%v: replaced concurrent output: %v", existing, err)
		}
		if !maps.Equal(live, generated(t, paths)) || hasJournal(paths) {
			t.Error("the refused import changed the output")
		}
		if err := Publish(t.Context(), same("fast"), nil); err != nil {
			t.Errorf("identical output: %v", err)
		}
		if err := Publish(t.Context(), since()("slow"), nil); err != nil {
			t.Errorf("the same command again: %v", err)
		}
	}
}

func TestSpaceWarning(t *testing.T) {
	disk := func(free int64) func(string) (uint64, int64, bool) {
		return func(string) (uint64, int64, bool) { return 1, free, true }
	}
	first := Need{Folders: map[string]Folder{"a": {}, "b": {}}, Size: 4e6}
	again := Need{Folders: map[string]Folder{"c": {size: 4e6}}, Size: 4e6}
	for _, tc := range []struct {
		needs []Need
		peak  int64
	}{
		{[]Need{first}, 4e6},
		{[]Need{first, first}, 8e6},
		{[]Need{again, again, again}, 8e6}, // replaced files make room for the next
		{[]Need{first, again}, 12e6},
	} {
		if text := spaceWarning(tc.needs, disk(tc.peak)); text != "" {
			t.Errorf("enough space: %s", text)
		}
		if text := spaceWarning(tc.needs, disk(tc.peak-1e6)); !strings.Contains(text, megabytes(tc.peak)) || !strings.Contains(text, megabytes(tc.peak-1e6)) {
			t.Errorf("got %q", text)
		}
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		if _, free, ok := freeSpace(t.TempDir()); !ok || free <= 0 {
			t.Errorf("free %d, %v", free, ok)
		}
	}
}

// Any number of imports can start at the same moment. Exactly one is live, and
// it is whole.
func TestSimultaneousPublications(t *testing.T) {
	paths := stagedPaths(t, 2, true)
	folders, err := Inspect(paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	results := make([]error, 8)
	var writers sync.WaitGroup
	for i := range results {
		writers.Go(func() {
			generations := batch(paths, fmt.Sprintf("writer%d", i))
			for j := range generations {
				folder := folders[paths[j]]
				generations[j].Since = &folder
			}
			results[i] = Publish(t.Context(), generations, nil)
		})
	}
	writers.Wait()
	winner := -1
	for i, err := range results {
		if err == nil {
			if winner >= 0 {
				t.Errorf("writers %d and %d both succeeded", winner, i)
			}
			winner = i
		}
	}
	if winner < 0 || hasJournal(paths) {
		t.Fatalf("no winner: %v", results)
	}
	for name, data := range generated(t, paths) {
		if filepath.Base(name) == "same.tf" && !strings.Contains(data, fmt.Sprintf("writer%d", winner)) {
			t.Errorf("%s is not from writer %d: %s", name, winner, data)
		}
	}
}

// Access lists can allow files, but no folders. That is enough for a report.
func TestCheckFilesNeedsNoFolder(t *testing.T) {
	dir := t.TempDir()
	deny := map[string][]string{
		"darwin":  {"/bin/chmod", "+a", "everyone deny add_subdirectory", dir},
		"windows": {"icacls", dir, "/deny", "*S-1-1-0:(AD)"},
	}[runtime.GOOS]
	if deny == nil {
		t.Skip("no such access list here")
	}
	if out, err := exec.Command(deny[0], deny[1:]...).CombinedOutput(); err != nil { // #nosec G204 -- the commands above
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err == nil {
		t.Skip("this user can create folders anyway")
	}
	if err := CheckWritable(dir); err == nil {
		t.Error("an import needs folders")
	}
	if err := CheckFiles(dir); err != nil {
		t.Errorf("refused a folder for files: %v", err)
	}
	if files := directory(t, dir); len(files) != 0 {
		t.Errorf("left %v", files)
	}
}
