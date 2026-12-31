//go:build linux || darwin

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A full disk can also cut a file off in the middle. With a limit for the size
// of every file, the system writes the part that fits and refuses the rest.
func TestPublicationShortWrites(t *testing.T) {
	var before syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
		t.Fatal(err)
	}
	const step = 41 // Bytes. The records of a journal have about 2,000.
	eachChange(t, stride(), func(t *testing.T, limit int, paths []string) (bool, error) {
		short := before
		short.Cur = uint64(limit) * step // #nosec G115 -- small and positive
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &short); err != nil {
			t.Fatal(err)
		}
		err := Publish(t.Context(), batch(paths, "after"), nil)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &before); err != nil {
			t.Fatal(err)
		}
		return err == nil, err
	})
}

// A backup that cannot be read says nothing about the file that it copies.
func TestUnreadableBackup(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("locals {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tx, err := begin(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.close()
	if err := tx.root.Mkdir(filepath.Clean(backup), 0o700); err != nil {
		t.Fatal(err)
	}
	old := syscall.Umask(0o777) // New files get no permissions.
	err = tx.copyBackup("main.tf", digest([]byte("locals {}\n")))
	syscall.Umask(old)
	if err == nil || !strings.Contains(err.Error(), "unsafe publication file permissions") || !strings.Contains(err.Error(), "the backup of main.tf") || strings.Contains(err.Error(), "differs") {
		t.Errorf("got %v", err)
	}
}
