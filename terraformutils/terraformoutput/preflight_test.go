// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Windows refuses to read a file that another handle has locked, so the lock
// file counts by size. Preflight must not read it either.
func directory(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case entry.IsDir():
			files[name] = "directory"
		case name == lockFile:
			info, err := entry.Info()
			if err != nil {
				t.Fatal(err)
			}
			files[name] = fmt.Sprintf("%d bytes", info.Size())
		default:
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			files[name] = string(data)
		}
	}
	return files
}

// Preflight must agree with Publish and leave no trace.
func TestPreflight(t *testing.T) {
	write := func(name, data string) func(*testing.T, string, *Generation) {
		return func(t *testing.T, dir string, _ *Generation) {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	published := func(t *testing.T, _ string, g *Generation) {
		if err := Publish(t.Context(), []Generation{*g}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, string, *Generation)
		want    string
	}{
		{"empty directory", nil, ""},
		{"user file", write("user.tf", "locals {}"), ""},
		{"same scope", published, ""},
		{"unmanaged state", write(stateName, "{}"), "unmanaged file"},
		{"broken manifest", write(manifestName, "{}"), "invalid output manifest"},
		{"other scope", func(t *testing.T, dir string, g *Generation) {
			published(t, dir, g)
			g.Owner = "other"
		}, "different import scope"},
		{"applied state", func(t *testing.T, dir string, g *Generation) {
			published(t, dir, g)
			write(stateName, `{"version":4,"serial":2}`)(t, dir, g)
		}, "refusing to replace modified file " + stateName},
		{"edited configuration", func(t *testing.T, dir string, g *Generation) {
			published(t, dir, g)
			write("one.tf", "locals {}")(t, dir, g)
		}, "refusing to replace modified file one.tf"},
		{"deleted state", func(t *testing.T, dir string, g *Generation) {
			published(t, dir, g)
			if err := os.Remove(filepath.Join(dir, stateName)); err != nil {
				t.Fatal(err)
			}
		}, stateName},
		{"fewer resources", func(t *testing.T, dir string, g *Generation) {
			published(t, dir, g)
			for service := range g.Counts {
				g.Counts = maps.Clone(g.Counts)
				g.Counts[service]--
			}
		}, "refusing missing or empty replacement"},
		{"interrupted", func(t *testing.T, dir string, _ *Generation) {
			if err := os.Mkdir(filepath.Join(dir, journal), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "then run: terraformer recover "},
		{"active writer", func(t *testing.T, dir string, _ *Generation) {
			tx, err := reserve(dir, true)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = tx.close() })
		}, "already active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			g := testGeneration(dir, "one")
			if tc.prepare != nil {
				tc.prepare(t, dir, &g)
			}
			before := directory(t, dir)
			err := Preflight(t.Context(), []Generation{{Path: g.Path, Owner: g.Owner, Counts: g.Counts}}, nil)
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			if after := directory(t, dir); !maps.Equal(before, after) {
				t.Errorf("changed %v to %v", before, after)
			}
			if err := Publish(t.Context(), []Generation{g}, nil); (err == nil) != (tc.want == "") {
				t.Errorf("Publish returned %v", err)
			}
		})
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err := Preflight(t.Context(), []Generation{testGeneration(missing, "one")}, nil); err != nil {
		t.Errorf("new destination: %v", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Error("created the destination")
	}
	if err := Preflight(t.Context(), []Generation{testGeneration(file, "one")}, nil); err == nil {
		t.Error("accepted a file as the destination")
	}
}
