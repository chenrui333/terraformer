// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangedStateReusesVerifiedConfiguration(t *testing.T) {
	dir := t.TempDir()
	g := testGeneration(dir, "item")
	if err := Publish(t.Context(), []Generation{g}, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "item.tf")
	old, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checkConfig := func() {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(original, got) {
			t.Fatalf("unchanged configuration was corrupted: %v", err)
		}
		if live, err := os.Stat(path); err != nil || !os.SameFile(old, live) {
			t.Fatalf("unchanged configuration was replaced: %v", err)
		}
	}
	statePath := filepath.Join(dir, stateName)
	prior, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	render := g.Render
	g.Render = func(stage string) ([]byte, error) {
		state, err := render(stage)
		return append(state, '\n'), err
	}
	_, stop := interruptPublication(t, nil, g)
	stop()
	checkConfig()
	if err := Recover(t.Context(), []string{dir}, nil); err != nil {
		t.Fatal(err)
	}
	checkConfig()
	if data, err := os.ReadFile(statePath); err != nil || !bytes.Equal(data, prior) {
		t.Fatalf("changed state did not roll back: %v", err)
	}
	if err := Publish(t.Context(), []Generation{g}, nil); err != nil {
		t.Fatal(err)
	}
	checkConfig()
	if data, err := os.ReadFile(statePath); err != nil || !bytes.Equal(data, append(prior, '\n')) {
		t.Fatalf("changed state did not commit: %v", err)
	}
	if err := os.WriteFile(path, []byte("user edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	g.Render = render
	if err := Publish(t.Context(), []Generation{g}, nil); err == nil || !strings.Contains(err.Error(), "modified file") {
		t.Fatalf("trusted a stale manifest: %v", err)
	}
}
