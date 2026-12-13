// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
)

func TestChunkedValidation(t *testing.T) {
	padding := strings.Repeat("x", validationChunk)
	head := "resource \"sample\" \"first\" {\n name = \"" + padding + "\"\n}\n"
	for _, tc := range []struct{ tail, want string }{
		{"resource \"sample\" \"last\" {\n}\n", ""},
		{"resource \"sample\" \"first\" {\n}\n", "duplicate or missing state"},
		{"resource \"sample\" \"last\" {\n", "invalid generated configuration"},
		{"resource \"sample\" \"last\" {\n}\nlocals { enabled = true }\nprovider \"sample\" {}\nterraform {}\n", ""},
		{"value = 1\nresource \"sample\" \"last\" {\n}\n", ""},
	} {
		dir := t.TempDir()
		g := Generation{Path: dir, Owner: "test", Counts: map[string]int{"sample": 2}, Render: func(stage string) ([]byte, error) {
			return []byte(`{"version":4,"resources":[{"type":"sample","name":"first"},{"type":"sample","name":"last"}]}`), PrintFile(filepath.Join(stage, "sample.tf"), []byte(head+tc.tail))
		}}
		err := Publish(t.Context(), []Generation{g}, nil)
		if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("tail %q: expected %q, got %v", tc.tail, tc.want, err)
		}
		if err != nil {
			assertAbsent(t, dir, stateName, "sample.tf")
		}
	}
	duplicate := "output \"one\" {}\nvalue = 1\n" + head + "value = 2\n"
	if err := validateBlocks("out.tf", []byte(duplicate), func(*hcl.Block) error { return nil }); err == nil || !strings.Contains(err.Error(), "duplicate top-level attribute") {
		t.Fatalf("duplicate across chunk boundary: %v", err)
	}
	for _, literal := range []string{"<<EOF\n" + padding + "\n}\nEOF", "1 /*" + padding + "\n}\n*/"} {
		data := fmt.Sprintf("output \"test\" {\n value = %s\n}\n", literal)
		seen := 0
		err := validateBlocks("out.tf", []byte(data), func(b *hcl.Block) error {
			if b.Labels[0] != "test" {
				t.Fatalf("unexpected label: %s", b.Labels[0])
			}
			seen++
			return nil
		})
		if err != nil || seen != 1 {
			t.Fatalf("multiline content was split: %v, %d blocks", err, seen)
		}
	}
}
