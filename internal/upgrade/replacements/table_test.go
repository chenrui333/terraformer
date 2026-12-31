// SPDX-License-Identifier: Apache-2.0

package replacements

import (
	"regexp"
	"strings"
	"testing"
)

func TestForced(t *testing.T) {
	tables["canary"] = "2.1.0\ndisk name,-note,zone- key.kind-,size key.inner.kind\ndisk@3.0.0 size\ndisk_type name"
	t.Cleanup(func() { delete(tables, "canary") })
	for _, tc := range []struct {
		typ, path, minor string
		changed, removed bool
	}{
		{"canary_disk", "name", "2.1", true, false},
		{"canary_disk", "zone", "2.1", true, true},
		{"canary_disk", "note", "2.1", false, true},
		{"canary_disk", "size", "2.1", false, false},
		{"canary_disk", "key.kind", "2.1", true, true},
		{"canary_disk", "key.size", "2.1", true, false},
		{"canary_disk", "key.inner.kind", "2.1", true, false},
		{"canary_disk", "inner.kind", "2.1", false, false},
		{"canary_disk", "key", "2.1", false, false},
		{"canary_disk", "", "2.1", false, false},
		{"canary_disk", "size", "3.0", true, false},
		{"canary_disk", "name", "3.0", false, false},
		{"canary_disk", "name", "2.10", false, false},
		{"canary_type", "name", "2.1", false, false},
		{"canary", "name", "2.1", false, false},
		{"other_disk", "name", "2.1", false, false},
	} {
		if got := Forced(tc.typ, tc.path, tc.minor, false); got != tc.changed {
			t.Errorf("%s %s %s changed: %t", tc.typ, tc.path, tc.minor, got)
		}
		if got := Forced(tc.typ, tc.path, tc.minor, true); got != tc.removed {
			t.Errorf("%s %s %s removed: %t", tc.typ, tc.path, tc.minor, got)
		}
	}
}

// A report repeats these names, so nothing else can be in the files.
func TestTables(t *testing.T) {
	if len(tables) == 0 {
		t.Fatal("no tables")
	}
	version := regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	line := regexp.MustCompile(`^[a-z0-9_]+(@\d+\.\d+\.\d+)?( ([a-z0-9_]+\.)*-?[a-z0-9_]+-?(,-?[a-z0-9_]+-?)*)+$`)
	for prefix, table := range tables {
		first, lines, _ := strings.Cut(table, "\n")
		if !version.MatchString(first) || lines == "" {
			t.Errorf("%s: no version or no types", prefix)
		}
		for text := range strings.SplitSeq(lines, "\n") {
			if !line.MatchString(text) {
				t.Errorf("%s: %q", prefix, text)
			}
		}
	}
}
