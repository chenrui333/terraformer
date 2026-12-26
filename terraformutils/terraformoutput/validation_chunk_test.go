// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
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
	if err := validateBlocks(t.Context(), "out.tf", []byte(duplicate), func(*hcl.Block) error { return nil }); err == nil || !strings.Contains(err.Error(), "duplicate top-level attribute") {
		t.Fatalf("duplicate across chunk boundary: %v", err)
	}
	for _, literal := range []string{"<<EOF\n" + padding + "\n}\nEOF", "1 /*" + padding + "\n}\n*/"} {
		data := fmt.Sprintf("output \"test\" {\n value = %s\n}\n", literal)
		seen := 0
		err := validateBlocks(t.Context(), "out.tf", []byte(data), func(b *hcl.Block) error {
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

func TestValidationCancellationOnFallback(t *testing.T) {
	// An escaped scalar forces normal parsing instead of shape reuse.
	data := strings.Repeat("output \"item\" {\n  value = \"line\\n\"\n}\n", 150)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := 0
	err := validateBlocks(ctx, "items.tf", []byte(data), func(*hcl.Block) error {
		seen++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || seen != 1 {
		t.Fatalf("visited %d blocks, err=%v", seen, err)
	}
}

func TestRepeatedBlocksRejectLateChanges(t *testing.T) {
	const row = "resource \"item\" \"name\" {\n  id = \"literal\"\n}\n"
	data := strings.Repeat(row, 150)
	for _, replacement := range []string{`"bad\q"`, `"${missing.}"`, `"unexpected" token`, "\"x\"\n  id = \"y\""} {
		broken := data + strings.Replace(row, `"literal"`, replacement, 1)
		if err := validateBlocks(t.Context(), "items.tf", []byte(broken), func(*hcl.Block) error { return nil }); err == nil {
			t.Errorf("accepted malformed repeated block with %q", replacement)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := 0
	err := validateBlocks(ctx, "items.tf", []byte(data), func(*hcl.Block) error {
		seen++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || seen != 1 {
		t.Fatalf("cancellation after first block: visited %d, err=%v", seen, err)
	}
}

// Block delimiters inside a heredoc are data. They must not size the index.
func TestRepeatedBlocksIndexStaysBounded(t *testing.T) {
	data := []byte("resource \"item\" \"first\" {\n  id = \"literal\"\n}\n\nresource \"item\" \"last\" {\n  id = <<EOF" +
		strings.Repeat("\n}\n", 1<<18) + "EOF\n}\n")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ok, err := validateRepeated(t.Context(), "items.tf", data, func(*hcl.Block) error { return nil })
	runtime.ReadMemStats(&after)
	if ok || err != nil {
		t.Fatalf("accepted a heredoc as a repeated block: %v", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 2*uint64(len(data)) {
		t.Errorf("allocated %d bytes to reject %d bytes", n, len(data))
	}
}

// Parts parse concurrently, but callers must see file order and real lines.
func TestChunkedValidationKeepsFileOrder(t *testing.T) {
	var b strings.Builder
	const count = 5000
	for i := range count {
		fmt.Fprintf(&b, "output \"o%d\" {\n  value = \"%s\"\n}\n", i, strings.Repeat("x", 80))
	}
	valid := b.String()
	next := 0
	visit := func(block *hcl.Block) error {
		if want := fmt.Sprintf("o%d", next); block.Labels[0] != want || block.DefRange.Start.Line != 3*next+1 {
			return fmt.Errorf("visited %s at line %d, want %s", block.Labels[0], block.DefRange.Start.Line, want)
		}
		next++
		return nil
	}
	if err := validateBlocks(t.Context(), "out.tf", []byte(valid), visit); err != nil || next != count {
		t.Fatalf("visited %d of %d blocks: %v", next, count, err)
	}
	broken := strings.Replace(valid, "\"o3000\" {", "\"o3000\" = {", 1)
	broken = strings.Replace(broken, "\"o4000\" {", "\"o4000\" = {", 1)
	next = 0
	err := validateBlocks(t.Context(), "out.tf", []byte(broken), visit)
	if err == nil || !strings.Contains(err.Error(), "out.tf:9001,") || next > 3000 {
		t.Fatalf("expected the first syntax error at line 9001 after %d blocks, got %v", next, err)
	}
}

// Reading outputs one by one must accept what decoding all of them did.
func TestWalkOutputs(t *testing.T) {
	for _, outputs := range []string{
		`null`, `{}`, `{"a":{"value":[1,{"b":null}],"type":"string"},"b":null}`, `{"a":{},"a":{}}`, `{"\ud800":{}}`,
		`{"a":5}`, `{"a":[]}`, `{"a":"b"}`, `[]`, `"a"`, `5`, `true`, ``, `{`, `{"a"`, `{"a":{}`, `{"a":{},}`, `{a:{}}`,
	} {
		for _, index := range []*stateIndex{nil, {}} {
			want := map[string]struct{}(nil)
			var dst any = new(struct{})
			if index != nil {
				dst = &want
			}
			wantErr := json.NewDecoder(strings.NewReader(outputs)).Decode(dst)
			dec := json.NewDecoder(strings.NewReader(`{"outputs":` + outputs))
			for range 2 {
				if _, err := dec.Token(); err != nil {
					t.Fatal(err)
				}
			}
			err := walkOutputs(dec, index)
			if (err == nil) != (wantErr == nil) {
				t.Errorf("%s: %v, decoder: %v", outputs, err, wantErr)
			}
			if err == nil && index != nil && (!maps.Equal(index.outputs, want) || (index.outputs == nil) != (want == nil)) {
				t.Errorf("%s: got %v, want %v", outputs, index.outputs, want)
			}
		}
	}
}
