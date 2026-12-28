// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// from makes a fault at the given change and at all later ones. It returns the
// number of changes so far.
func from(t *testing.T, step int, inject func(op string) error) *int {
	t.Helper()
	count := new(int)
	fault = func(op, _ string) error {
		*count++
		if *count > step {
			return inject(op)
		}
		return nil
	}
	t.Cleanup(func() { fault = nil })
	return count
}

// generated returns the content of every file outside the locks and journals.
func generated(t *testing.T, paths []string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for i, path := range paths {
		for _, dir := range []string{"", "data"} {
			entries, err := os.ReadDir(filepath.Join(path, dir))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			for _, entry := range entries {
				name := filepath.Join(dir, entry.Name())
				if entry.IsDir() || strings.HasPrefix(name, journal) {
					continue
				}
				data, err := os.ReadFile(filepath.Join(path, name))
				if err != nil {
					t.Fatal(err)
				}
				files[filepath.Join(strconv.Itoa(i), name)] = string(data)
			}
		}
	}
	return files
}

// emptyOrCopied returns two folders with the given output of an earlier import.
func emptyOrCopied(t *testing.T, files map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(data), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return []string{filepath.Join(dir, "0"), filepath.Join(dir, "1")}
}

func batch(paths []string, value string) []Generation {
	var generations []Generation
	for _, path := range paths {
		generations = append(generations, stagedGeneration(path, value))
	}
	return generations
}

func hasJournal(paths []string) bool {
	for _, path := range paths {
		for _, name := range []string{journal, committedFile, rolledBackFile} {
			if _, err := os.Lstat(filepath.Join(path, name)); err == nil {
				return true
			}
		}
	}
	return false
}

// settle does what a user has to do after a failure or crash: recover if there
// is a journal, and run the same import again. The output must be one whole
// generation after each step.
func settle(t *testing.T, paths []string, old, next map[string]string, failure error, again bool) (recovered bool) {
	t.Helper()
	if hasJournal(paths) {
		recovered = true
		if failure != nil && !strings.Contains(failure.Error(), "terraformer recover") {
			t.Errorf("left a journal without a way out: %v", failure)
		}
		before := generated(t, paths)
		if err := Publish(t.Context(), batch(paths, "after"), nil); err == nil || !strings.Contains(err.Error(), "terraformer recover") {
			t.Errorf("the next import did not ask for recovery: %v", err)
		}
		if !maps.Equal(before, generated(t, paths)) {
			t.Error("a refused import changed the output")
		}
		if err := Recover(t.Context(), paths, nil); err != nil {
			t.Fatalf("recovery: %v", err)
		}
		if hasJournal(paths) {
			t.Error("recovery left a journal")
		}
	}
	live := generated(t, paths)
	if !maps.Equal(live, old) && !maps.Equal(live, next) {
		t.Errorf("mixed output: %v", live)
	}
	if failure != nil && !maps.Equal(live, old) {
		t.Errorf("a failed import is live: %v", failure)
	}
	if !again {
		return recovered
	}
	if err := Publish(t.Context(), batch(paths, "after"), nil); err != nil {
		t.Fatalf("the same import again: %v", err)
	}
	if live := generated(t, paths); !maps.Equal(live, next) || hasJournal(paths) {
		t.Errorf("the same import again wrote %v", live)
	}
	return recovered
}

// eachChange calls stop with 0, 1, 2 and so on until the publication ends before
// that many changes, for new folders and for folders with an earlier import.
func eachChange(t *testing.T, stop func(t *testing.T, step int, paths []string) (finished bool, err error)) {
	first := emptyOrCopied(t, nil)
	if err := Publish(t.Context(), batch(first, "before"), nil); err != nil {
		t.Fatal(err)
	}
	earlier := generated(t, first)
	if err := Publish(t.Context(), batch(first, "after"), nil); err != nil {
		t.Fatal(err)
	}
	next := generated(t, first)
	for name, old := range map[string]map[string]string{"new": {}, "existing": earlier} {
		t.Run(name, func(t *testing.T) {
			recoveries := 0
			for step := 0; ; step++ {
				paths := emptyOrCopied(t, old)
				finished, err := stop(t, step, paths)
				if finished && (step == 0 || err != nil || !maps.Equal(generated(t, paths), next)) {
					t.Fatalf("finished %v after %d changes: %v", finished, step, err)
				}
				// The folders are as before or as after any other import now,
				// so a sample shows that the next one works.
				if settle(t, paths, old, next, err, finished || step%8 == 0) {
					recoveries++
				}
				if t.Failed() {
					t.Fatalf("stopped at change %d", step)
				}
				if finished {
					t.Logf("%d changes, %d recoveries", step, recoveries)
					return
				}
			}
		})
	}
}

// Each fault starts at one change and stays. The command must report it and
// leave the old output, or a journal and the way out.
func TestPublicationFaults(t *testing.T) {
	for name, inject := range map[string]func(op string) error{
		"disk full": func(op string) error {
			if op == "mkdir" || op == "open" || op == "link" {
				return syscall.ENOSPC
			}
			return nil
		},
		"permission": func(op string) error {
			if op == "sync" {
				return syscall.EIO
			}
			return os.ErrPermission
		},
		"SIGTERM": nil,
	} {
		t.Run(name, func(t *testing.T) {
			eachChange(t, func(t *testing.T, step int, paths []string) (bool, error) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				act := inject
				if act == nil {
					act = func(string) error { cancel(); return nil }
				}
				count := from(t, step, act)
				err := Publish(ctx, batch(paths, "after"), nil)
				fault = nil
				return *count <= step, err
			})
		})
	}
}

const (
	killStep  = "TERRAFORMER_TEST_KILL"
	killPaths = "TERRAFORMER_TEST_PATHS"
)

// childEnvironment has only what a test process needs, and no credentials.
func childEnvironment() []string {
	var env []string
	for _, name := range []string{"PATH", "TMPDIR", "TMP", "TEMP", "SystemRoot", "PATHEXT", "USERPROFILE", "HOME", "STORAGE_EMULATOR_HOST"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// killed runs the named test again in a process that is killed before a change.
func killed(t *testing.T, test string, step int, paths []string) bool {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+test+"$") // #nosec G204 G702 -- this test binary
	cmd.Env = append(childEnvironment(), killStep+"="+strconv.Itoa(step), killPaths+"="+strings.Join(paths, "\n"))
	out, err := cmd.CombinedOutput()
	if err != nil && strings.Contains(string(out), "FAIL") {
		t.Fatalf("%v: %s", err, out)
	}
	return err != nil
}

// victim prepares the process that killed started. It returns nil in the parent.
func victim(t *testing.T) []string {
	step, err := strconv.Atoi(os.Getenv(killStep))
	if err != nil {
		return nil
	}
	from(t, step, func(string) error {
		self, err := os.FindProcess(os.Getpid())
		if err := errors.Join(err, self.Kill()); err != nil {
			panic(err)
		}
		select {}
	})
	return strings.Split(os.Getenv(killPaths), "\n")
}

// No handler runs after kill -9, a crash of the system or a power failure.
func TestPublicationKilled(t *testing.T) {
	if paths := victim(t); paths != nil {
		if err := Publish(t.Context(), batch(paths, "after"), nil); err != nil {
			t.Fatal(err)
		}
		return
	}
	eachChange(t, func(t *testing.T, step int, paths []string) (bool, error) {
		finished := !killed(t, "TestPublicationKilled", step, paths)
		// Kill the recovery too, at a point that moves with the first one.
		if hasJournal(paths) {
			killed(t, "TestRecoveryKilled", step/2, paths)
		}
		return finished, nil
	})
}

func TestRecoveryKilled(t *testing.T) {
	paths := victim(t)
	if paths == nil {
		t.Skip("part of TestPublicationKilled")
	}
	if err := Recover(t.Context(), paths, nil); err != nil {
		t.Fatal(err)
	}
}
