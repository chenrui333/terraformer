// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The next import knows only its own folders. Its error must still have the
// command that works, or say what is missing.
func TestUnfinishedCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	first, second, third := "it's first", "-second", filepath.Join(t.TempDir(), "third")
	command := `terraformer recover -- 'it'\''s first' -second`
	if runtime.GOOS == "windows" {
		command = `terraformer recover -- "it's first" -second`
	}
	for _, tc := range []struct {
		name    string
		crash   func(*testing.T)
		next    []string
		command string
		files   string
	}{
		{"before the record", func(t *testing.T) { crashStaging(t, []string{first, second}, "all staged") }, []string{first, second}, command, "files are as before"},
		{"while writing", func(t *testing.T) { crashWriting(t, first, second) }, []string{third, second, first}, command, "different imports"},
		{"only the first folder", func(t *testing.T) { crashWriting(t, first, second) }, []string{first}, command, "different imports"},
		{"without the first folder", func(t *testing.T) { crashWriting(t, first, second) }, []string{third, second}, "", "Its first folder was " + first},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.crash(t)
			next := batch(tc.next, "after")
			for name, err := range map[string]error{
				"inspect":   inspected(tc.next),
				"preflight": Preflight(t.Context(), next, nil),
				"publish":   Publish(t.Context(), next, nil),
			} {
				e, ok := errors.AsType[*UnfinishedError](err)
				if !ok || e.Live || e.Command() != tc.command || !strings.Contains(err.Error(), tc.command) || !strings.Contains(err.Error(), tc.files) {
					t.Errorf("%s: %v", name, err)
				}
			}
			if tc.files == "different imports" {
				if err := Recover(t.Context(), []string{first, "./" + second}, nil); err == nil || !strings.Contains(err.Error(), "same path") {
					t.Errorf("another spelling: %v", err)
				}
			}
			if err := Recover(t.Context(), []string{first, second}, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func crashWriting(t *testing.T, paths ...string) {
	t.Helper()
	_, closeWriter := interruptPublication(t, nil, batch(paths, "after")...)
	closeWriter()
}

func inspected(paths []string) error {
	_, err := Inspect(paths, nil)
	return err
}
