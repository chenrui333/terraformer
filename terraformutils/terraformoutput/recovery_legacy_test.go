// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverLegacyReduction(t *testing.T) {
	dir := t.TempDir()
	old := testGeneration(dir, "before")
	if err := Publish(t.Context(), []Generation{old}, nil); err != nil {
		t.Fatal(err)
	}
	// Construct an interrupted legacy intent using the real backup and
	// journal writer. Older versions accepted a nonempty two-to-one drop.
	txs, stop := interruptPublication(t, nil, testGeneration(dir, "after"))
	tx := txs[0]
	state := []byte(`{"version":4,"resources":[{"type":"test_item","name":"before"},{"type":"test_item","name":"second"}]}`)
	config := []byte("resource \"test_item\" \"before\" {}\nresource \"test_item\" \"second\" {}\n")
	tx.Old.Counts["items"] = 2
	tx.Old.Files = map[string]string{stateName: digest(state), "before.tf": digest(config)}
	data, err := json.MarshalIndent(tx.Old, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	tx.Old.Files[manifestName] = digest(data)
	for name, content := range map[string][]byte{stateName: state, "before.tf": config, manifestName: data} {
		if err := os.WriteFile(filepath.Join(dir, backup, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.save(); err != nil {
		t.Fatal(err)
	}
	stop()
	if err := Recover(t.Context(), []string{dir}, nil); err != nil {
		t.Fatal(err)
	}
	for name, want := range tx.Old.Files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || digest(got) != want {
			t.Fatalf("failed to restore %s: %v", name, err)
		}
	}
	assertAbsent(t, dir, "after.tf", journal)
}
