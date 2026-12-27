// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPublicationRejectsOverlappingDestinations(t *testing.T) {
	for _, tc := range []string{"nested", "alias", "journal alias"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			child := filepath.Join(dir, "data")
			if tc != "nested" {
				target := dir
				if tc == "journal alias" {
					target = filepath.Join(dir, journal)
					if err := os.Mkdir(target, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(target, alias); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
				child = filepath.Join(alias, "data")
			}
			batch := []Generation{testGeneration(child, "child"), testGeneration(dir, "parent")}
			want := "overlapping output destinations"
			if tc == "journal alias" {
				want = "destination cannot be inside an import journal"
			}
			if err := Publish(t.Context(), batch, nil); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("got %v, want %q", err, want)
			}
			assertAbsent(t, dir, "data", "parent.tf", stateName, lockFile, journal+"/data")
		})
	}
}

func TestPublicationLosesReservation(t *testing.T) {
	for _, tc := range []string{"lock", "journal", "stage"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			outside := t.TempDir()
			g := testGeneration(dir, "live")
			render := g.Render
			g.Render = func(stage string) ([]byte, error) {
				state, err := render(stage)
				if err != nil {
					return nil, err
				}
				switch tc {
				case "lock":
					path := filepath.Join(dir, lockFile)
					if err := os.Rename(path, path+".held"); err != nil {
						t.Skipf("cannot rename held lock: %v", err)
					}
					return state, os.WriteFile(path, nil, 0o600)
				case "journal":
					path := filepath.Join(dir, journal)
					if err := os.Rename(path, path+".held"); err != nil {
						t.Fatal(err)
					}
					if err := os.MkdirAll(stage, 0o700); err != nil {
						t.Fatal(err)
					}
					return nil, os.WriteFile(filepath.Join(stage, "other.tf"), []byte("unrelated"), 0o600)
				default:
					if err := os.Rename(stage, stage+".held"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(outside, stage); err != nil {
						t.Skipf("symlink unavailable: %v", err)
					}
					return state, nil
				}
			}
			if err := Publish(t.Context(), []Generation{g}, nil); err == nil {
				t.Error("published after losing the reservation")
			}
			assertAbsent(t, dir, "live.tf", stateName, manifestName)
			assertAbsent(t, outside, stateName, manifestName)
			if tc == "journal" {
				if got, err := os.ReadFile(filepath.Join(dir, staged, "other.tf")); err != nil || string(got) != "unrelated" {
					t.Fatalf("deleted replacement workspace: %v", err)
				}
			}
		})
	}
}

func TestPublicationRejectsPublicStagedState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX permissions")
	}
	a, b := t.TempDir(), t.TempDir()
	g := testGeneration(b, "second")
	render := g.Render
	g.Render = func(stage string) ([]byte, error) {
		if err := os.Chmod(filepath.Join(a, staged, stateName), 0o644); err != nil {
			t.Fatal(err)
		}
		return render(stage)
	}
	if err := Publish(t.Context(), []Generation{testGeneration(a, "first"), g}, nil); err == nil {
		t.Error("published world-readable Terraform state")
	}
	assertAbsent(t, a, "first.tf", stateName, manifestName)
	assertAbsent(t, b, "second.tf", stateName, manifestName)
}

func TestPublicationRejectsIncompleteOwnership(t *testing.T) {
	dir := t.TempDir()
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, manifestName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var old manifest
	if err := json.Unmarshal(data, &old); err != nil {
		t.Fatal(err)
	}
	delete(old.Files, stateName)
	if err := os.Remove(filepath.Join(dir, stateName)); err != nil {
		t.Fatal(err)
	}
	data, err = json.MarshalIndent(old, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, dir, "before.tf", manifestName)()
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "after")}, nil); err == nil {
		t.Error("accepted an owner record that recovery cannot restore")
	}
	assertAbsent(t, dir, "after.tf", stateName)
}

func TestPublicationKeepsAddressesOfNamesakes(t *testing.T) {
	const digest = "-6b86b273ff34fce1"
	generation := func(dir string, names map[string]string) Generation { // name to ID
		g := testGeneration(dir, "main")
		g.Counts = map[string]int{"items": len(names)}
		g.Render = func(stage string) ([]byte, error) {
			var state, config []string
			for _, name := range slices.Sorted(maps.Keys(names)) {
				state = append(state, fmt.Sprintf(`{"type":"test_item","name":%q,"instances":[{"attributes":{"id":%q}}]}`, name, names[name]))
				config = append(config, fmt.Sprintf("resource \"test_item\" %q {}", name))
			}
			return []byte(`{"version":4,"resources":[` + strings.Join(state, ",") + "]}"), PrintFile(filepath.Join(stage, "main.tf"), []byte(strings.Join(config, "\n")))
		}
		return g
	}
	one := map[string]string{"web": "1"}
	two := map[string]string{"web" + digest: "1", "web-d4735e3a265e16ee": "2"}
	for name, tc := range map[string]struct {
		before, after map[string]string
		refused       bool
	}{
		"first import":        {nil, two, false},
		"namesake appears":    {one, two, true},
		"namesake disappears": {two, map[string]string{"web": "1", "db": "3"}, true},
		"same names":          {two, map[string]string{"web" + digest: "1", "web-d4735e3a265e16ee": "2", "db": "3"}, false},
		"renamed object":      {one, map[string]string{"shop": "1"}, false},
		"replaced object":     {one, map[string]string{"web": "4", "web" + digest: "5"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.before != nil {
				if err := Publish(t.Context(), []Generation{generation(dir, tc.before)}, nil); err != nil {
					t.Fatal(err)
				}
				if tc.refused {
					defer captureFiles(t, dir, "main.tf", stateName, manifestName)()
				}
			}
			err := Publish(t.Context(), []Generation{generation(dir, tc.after)}, nil)
			if !tc.refused && err != nil {
				t.Fatal(err)
			}
			if tc.refused && (err == nil || !strings.Contains(err.Error(), "test_item.web"+digest) || !strings.Contains(err.Error(), "terraform state mv")) {
				t.Fatalf("got %v", err)
			}
			assertAbsent(t, dir, journal)
		})
	}
}

func BenchmarkPublicationChanged(b *testing.B) {
	dir := b.TempDir()
	generations := []Generation{testGeneration(dir, "item")}
	padding := bytes.Repeat([]byte("x"), 128<<10)
	state := append([]byte(`{"version":4,"resources":[{"type":"test_item","name":"item"}],"padding":"`), padding...)
	state = append(state, `"}`...)
	generations[0].Render = func(stage string) ([]byte, error) {
		state[len(state)-3] ^= 1
		return state, fileCreator(stageFile).write(filepath.Join(stage, "item.tf"), []byte(`resource "test_item" "item" {}`))
	}
	if err := Publish(b.Context(), generations, nil); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := Publish(b.Context(), generations, nil); err != nil {
			b.Fatal(err)
		}
	}
}
