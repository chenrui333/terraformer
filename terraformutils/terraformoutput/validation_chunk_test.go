// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	hcljson "github.com/hashicorp/hcl/v2/json"
)

func opener(data []byte) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }
}

// validateText chooses between both validators like a staged file.
func validateText(ctx context.Context, name string, data []byte, visit func(*hcl.Block) error) error {
	if _, ok, err := validateRepeated(ctx, name, bufio.NewReaderSize(nil, 4*validationChunk), opener(data), visit); ok || err != nil {
		return err
	}
	return validateBlocks(ctx, name, data, visit)
}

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
	if err := validateText(t.Context(), "out.tf", []byte(duplicate), func(*hcl.Block) error { return nil }); err == nil || !strings.Contains(err.Error(), "duplicate top-level attribute") {
		t.Fatalf("duplicate across chunk boundary: %v", err)
	}
	for _, literal := range []string{"<<EOF\n" + padding + "\n}\nEOF", "1 /*" + padding + "\n}\n*/"} {
		data := fmt.Sprintf("output \"test\" {\n value = %s\n}\n", literal)
		seen := 0
		err := validateText(t.Context(), "out.tf", []byte(data), func(b *hcl.Block) error {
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
	err := validateText(ctx, "items.tf", []byte(data), func(*hcl.Block) error {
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
		if err := validateText(t.Context(), "items.tf", []byte(broken), func(*hcl.Block) error { return nil }); err == nil {
			t.Errorf("accepted malformed repeated block with %q", replacement)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	seen := 0
	err := validateText(ctx, "items.tf", []byte(data), func(*hcl.Block) error {
		seen++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || seen != 1 {
		t.Fatalf("cancellation after first block: visited %d, err=%v", seen, err)
	}
}

func TestScalarLiteral(t *testing.T) {
	label := regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9-]*$`)
	traversal := regexp.MustCompile(`^\$\{[a-zA-Z_][a-zA-Z_0-9-]*(\.[a-zA-Z_][a-zA-Z_0-9-]*)+\}$`)
	const alphabet = "aZ_0-.${}@[`{ \n\xc3"
	var all func(text string)
	all = func(text string) {
		if got, want := plainLabel([]byte(text)), label.MatchString(text); got != want {
			t.Errorf("label %q = %t", text, got)
		}
		for _, value := range []string{"${" + text + "}", "${a" + text, "${a.b" + text + "}"} {
			if got, want := scalarLiteral([]byte(value)), traversal.MatchString(value); got != want {
				t.Errorf("value %q = %t", value, got)
			}
		}
		if len(text) < 4 {
			for i := range len(alphabet) {
				all(text + alphabet[i:i+1])
			}
		}
	}
	all("")
}

// Both validators must agree on every file that the faster one accepts.
func TestRepeatedBlocksMatchParser(t *testing.T) {
	const row = "resource \"item\" \"%s\" {\n  id   = \"%s\"\n  zone = \"${other.zone.id}\"\n}\n"
	block := func(name, id string) string { return fmt.Sprintf(row, name, id) }
	regular := block("a", "1") + "\n" + block("b", "") + block("c", "x y") + "\n"
	for name, tc := range map[string]struct {
		data     string
		repeated bool
	}{
		"regular":           {regular, true},
		"one block":         {block("a", "1"), true},
		"outputs":           {"output \"a\" {\n  value = \"${item.a.id}\"\n}\noutput \"b\" {\n  value = \"x\"\n}\n", true},
		"no attributes":     {"resource \"item\" \"a\" {\n}\n\nresource \"item\" \"b\" {\n}\n", true},
		"leading blank":     {"\n" + regular, false},
		"two blank lines":   {block("a", "1") + "\n\n" + block("b", "2"), false},
		"no final newline":  {strings.TrimSuffix(regular, "\n\n"), false},
		"unfinished block":  {regular + "resource \"item\" \"d\" {\n  id   = \"1\"\n", false},
		"other type":        {regular + strings.Replace(block("d", "1"), "item", "other", 1), false},
		"other attribute":   {regular + strings.Replace(block("d", "1"), "zone =", "area =", 1), false},
		"missing attribute": {regular + "resource \"item\" \"d\" {\n  id   = \"1\"\n}\n", false},
		"escaped value":     {regular + block("d", `\n`), false},
		"template":          {regular + block("d", "${upper(1)}"), false},
		"long value":        {regular + block("d", strings.Repeat("x", 40<<10)), false},
		"comment":           {regular + "# note\n" + block("d", "1"), false},
		"windows lines":     {strings.ReplaceAll(regular, "\n", "\r\n"), false},
		"empty":             {"", false},
	} {
		list := func(rows *[]string) func(*hcl.Block) error {
			return func(b *hcl.Block) error {
				*rows = append(*rows, fmt.Sprint(b.Type, b.Labels, b.DefRange.Start.Line))
				return nil
			}
		}
		var got, want []string
		sum, ok, err := validateRepeated(t.Context(), "items.tf", bufio.NewReaderSize(nil, 4*validationChunk), opener([]byte(tc.data)), list(&got))
		if err != nil || ok != tc.repeated {
			t.Errorf("%s: repeated = %t, %v", name, ok, err)
		}
		if !ok && len(got) != 0 {
			t.Errorf("%s: visited %v before falling back", name, got)
		}
		if ok {
			if err := validateBlocks(t.Context(), "items.tf", []byte(tc.data), list(&want)); err != nil || !slices.Equal(got, want) || sum != digest([]byte(tc.data)) {
				t.Errorf("%s: got %v and digest %s, want %v: %v", name, got, sum, want, err)
			}
		}
	}
	reads := 0
	_, _, err := validateRepeated(t.Context(), "items.tf", bufio.NewReaderSize(nil, 4*validationChunk), func() (io.ReadCloser, error) {
		reads++
		return opener([]byte(regular + strings.Repeat(block("d", "1"), reads)))()
	}, func(*hcl.Block) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "changed during validation") {
		t.Errorf("accepted a file that changed between passes: %v", err)
	}
}

// Block delimiters inside a heredoc are data. They must not size the index.
func TestRepeatedBlocksIndexStaysBounded(t *testing.T) {
	data := []byte("resource \"item\" \"first\" {\n  id = \"literal\"\n}\n\nresource \"item\" \"last\" {\n  id = <<EOF" +
		strings.Repeat("\n}\n", 1<<18) + "EOF\n}\n")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, ok, err := validateRepeated(t.Context(), "items.tf", bufio.NewReaderSize(nil, 4*validationChunk), opener(data), func(*hcl.Block) error { return nil })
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
	if err := validateText(t.Context(), "out.tf", []byte(valid), visit); err != nil || next != count {
		t.Fatalf("visited %d of %d blocks: %v", next, count, err)
	}
	broken := strings.Replace(valid, "\"o3000\" {", "\"o3000\" = {", 1)
	broken = strings.Replace(broken, "\"o4000\" {", "\"o4000\" = {", 1)
	next = 0
	err := validateText(t.Context(), "out.tf", []byte(broken), visit)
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

// The blocks of a JSON file must be the ones that HCL finds.
func TestJSONBlocksMatchParser(t *testing.T) {
	schema := &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "resource", LabelNames: []string{"type", "name"}}, {Type: "output", LabelNames: []string{"name"}}}}
	for data, valid := range map[string]bool{
		`{}`: true,
		`{"provider":{"item":{}},"terraform":{"required_providers":[{}]},"value":1}`:                                                                          true,
		`{"resource":{"item":{"b":{"id":"1","nested":[{"a":null}]},"a":{}},"other":{"a":{}}},"output":{"z":{"value":"${item.a.id}"},"b":{"value":"\u00e9"}}}`: true,
		`{"resource":{},"output":{}}`:                    false,
		`{"resource":{"item":{}}}`:                       false,
		`{"output":{}}`:                                  false,
		`{"resource":{"item":{"a":[{"id":"1"}]}}}`:       true,
		`{"resource":{"item":{"a":"text"}}}`:             false,
		`{"resource":{"item":["a"]}}`:                    false,
		`{"resource":{"item":{"a":{}}},"output":{"b":{}`: false,
		`{"resource":{"item":{"a":{}}}} {}`:              false,
		`{"resource":{"item":{"a":{"id":01}}}}`:          false,
		`{"resource":{"item":{"a":{"id":1,}}}}`:          false,
		`{"output":{"a":1}}`:                             false,
		`[]`:                                             false,
		``:                                               false,
	} {
		list := func(blocks hcl.Blocks) []string {
			var labels []string
			for _, b := range blocks {
				labels = append(labels, b.Type+" "+strings.Join(b.Labels, "."))
			}
			slices.Sort(labels)
			return labels
		}
		var want []string
		file, diags := hcljson.Parse([]byte(data), "a.tf.json")
		if !diags.HasErrors() {
			var content *hcl.BodyContent
			content, _, diags = file.Body.PartialContent(schema)
			want = list(content.Blocks)
		}
		blocks, err := jsonBlocks([]byte(data))
		if (err == nil) != valid || valid && (diags.HasErrors() || !slices.Equal(list(blocks), want)) {
			t.Errorf("%s: got %v and %v, HCL has %v and %v", data, list(blocks), err, want, diags)
		}
		if !valid && !diags.HasErrors() && data != "[]" && !strings.Contains(data, `"text"`) && !strings.Contains(data, `"a":1`) {
			t.Errorf("%s: HCL accepts it", data)
		}
	}
	// HCL would merge these into two blocks with one address.
	if _, err := jsonBlocks([]byte(`{"resource":{"item":{"a":{}, "a":{}}}}`)); err == nil {
		t.Error("accepted a repeated name")
	}
}
