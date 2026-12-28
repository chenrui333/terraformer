// SPDX-License-Identifier: Apache-2.0

package openpath

import (
	"os"
	"path/filepath"
	"testing"
)

// The resolved path must name what the system opens, on every system.
func TestResolveFindsTheOpenedFile(t *testing.T) {
	here, there := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(there, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(there, "sub"), filepath.Join(here, "link")); err != nil {
		t.Skip(err)
	}
	for _, dir := range []string{here, there, filepath.Join(there, "sub")} {
		if err := os.WriteFile(filepath.Join(dir, "file"), []byte(dir), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(here)
	const sep = string(filepath.Separator)
	for _, path := range []string{"file", "link" + sep + "file", "link" + sep + ".." + sep + "file", here + sep + "link" + sep + ".." + sep + "file"} {
		want, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := Resolve(path)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.Stat(resolved); err != nil || !os.SameFile(want, got) {
			t.Errorf("%s: resolved to another file (%v)", path, err)
		}
	}
}
