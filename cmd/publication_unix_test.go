//go:build !windows

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Reading a pipe without a writer, or an endless device, would never end.
func TestPlanInspectionRefusesStreams(t *testing.T) {
	quietLog(t)
	for name, create := range map[string]func(path string) error{
		"pipe":   func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"device": func(path string) error { return os.Symlink("/dev/zero", path) },
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "sample", "terraformer", "one", "plan.json")
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), create(path)); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			done <- importRegions(t, &importRun{ctx: t.Context(), command: importreport.CommandPlan}, dir, disks("a"))
		}()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "non-regular plan") {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: still reading", name)
		}
	}
}
