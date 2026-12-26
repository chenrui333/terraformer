// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

func FuzzHCLLiteral(f *testing.F) {
	for _, s := range []string{"", "a\b\fb", `\b\f`, "\x00\t\r\n\"", "☃", "${item} %{ if false }", "\\\b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if !utf8.ValidString(text) {
			t.Skip()
		}
		expr, diags := hclsyntax.ParseExpression([]byte(quoteHCLString(text)), "literal.tf", hcl.InitialPos)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		got, diags := expr.Value(nil)
		if diags.HasErrors() || !got.RawEquals(cty.StringVal(text)) {
			t.Fatalf("literal %q became %s: %v", text, got.GoString(), diags)
		}
	})
}

// Streaming decides per block, and flushes between blocks, but must produce the
// bytes of the general writer over a complete file.
func TestStreamedBlocksMatchCompleteFile(t *testing.T) {
	bodies := []map[string]any{
		{},
		{"name": "é", "enabled": true, "count": json.Number("9007199254740993"), "ratio": 0.5, "unset": nil},
		{"ref": "${example_entry.parent.id}", "long_attribute": "<a href=\"x\">&\\</a>", "b": "tab\t\b\f\u2028"},
		{"expr": "${length(example_entry.list)+1} of ${ example_entry.parent.id }", "a": 1, "long": "x"},
		{"directive": "%{ if true }x%{ endif }", "short": "$${literal}"},
		{"policy": "<<EOF\n{\"a\": {\"b\":[1,2]}}\nEOF", "a": "x", "text": "<<TXT\nresource \"a\" \"b\" {\n\n  }\nTXT"},
		{"tags": map[string]any{"a": "1", "long key": "2"}, "rule": []any{map[string]any{"from": 1, "protocol": "tcp"}}, "ids": []any{"b", "a"}},
		{"for": "reserved", "dotted.key": "quoted"},
		{"large": strings.Repeat("0123456789", hclChunk/10)},
	}
	for _, sorted := range []bool{true, false} {
		blocks := []HCLBlock{}
		resources := map[string]any{}
		outputs := map[string]any{}
		arguments := map[string]struct{}{"tags": {}}
		for _, typ := range []string{"example_a", "example_b"} {
			rows := map[string]any{}
			resources[typ] = rows
			for i, body := range bodies {
				if !sorted {
					body = map[string]any{"only": body["name"]}
				}
				name := fmt.Sprintf("row%d", i)
				rows[name] = body
				blocks = append(blocks, HCLBlock{"resource", typ, name, body, arguments})
			}
		}
		check := func(kind string, section map[string]any, blocks []HCLBlock) {
			t.Helper()
			want, err := hclPrint(map[string]any{kind: section}, arguments, true)
			if err != nil {
				t.Fatal(err)
			}
			var got bytes.Buffer
			if err := WriteHCLBlocks(&got, slices.Values(blocks), sorted); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want) {
				t.Errorf("streamed %s differ from the complete file\n%s\n%s", kind, &got, want)
			}
		}
		check("resource", resources, blocks)
		blocks = blocks[:len(bodies)]
		for i := range blocks {
			blocks[i].Kind, blocks[i].Type = "output", ""
			outputs[blocks[i].Name] = blocks[i].Body
		}
		check("output", outputs, blocks)
	}
}

func TestDuplicateResourceKeepsFirstShape(t *testing.T) {
	kept := NewSimpleResource("id", "same", "example_entry", "example", nil)
	kept.Item = map[string]any{"rule": map[string]any{"port": 1}}
	dropped := NewSimpleResource("id", "same", "example_entry", "example", nil)
	dropped.Item = map[string]any{"rule": map[string]any{"port": 2}}
	dropped.ObjectArguments = []string{"rule"}
	data, err := HclPrintResource([]Resource{kept, dropped}, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	if want := "resource \"example_entry\" \"tfer--same\" {\n  rule {\n    port = 1\n  }\n}\n"; string(data) != want {
		t.Fatalf("a dropped duplicate changed the configuration:\n%s", data)
	}
}

func TestStreamedBlockErrors(t *testing.T) {
	block := HCLBlock{Kind: "resource", Type: "example_entry", Name: "a", Body: map[string]any{"a": strings.Repeat("x", hclChunk)}}
	if err := WriteHCLBlocks(brokenWriter{}, slices.Values([]HCLBlock{block, block}), true); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("lost write failure: %v", err)
	}
	block.Body = nil
	if err := WriteHCLBlocks(io.Discard, slices.Values([]HCLBlock{block}), true); err == nil {
		t.Error("accepted a resource without a body")
	}
}

func TestStreamedBlocksReportShortWrites(t *testing.T) {
	block := HCLBlock{Kind: "resource", Type: "example_entry", Name: "a", Body: map[string]any{"a": strings.Repeat("x", hclChunk)}}
	for _, blocks := range [][]HCLBlock{{block, block}, {{Kind: "output", Name: "last", Body: map[string]any{}}}} {
		if err := WriteHCLBlocks(shortWriter{}, slices.Values(blocks), true); !errors.Is(err, io.ErrShortWrite) {
			t.Errorf("lost short write: %v", err)
		}
	}
}

func TestPrintResourceDiscardsPartialConfiguration(t *testing.T) {
	first := NewSimpleResource("id", "a", "example_entry", "example", nil)
	first.Item = map[string]any{"text": strings.Repeat("x", hclChunk)}
	last := NewSimpleResource("id", "b", "example_entry", "example", nil)
	last.Item = map[string]any{"number": math.NaN()}
	data, err := HclPrintResource([]Resource{first, last}, nil, "hcl", true)
	if err == nil || data != nil {
		t.Errorf("returned %d bytes with error %v", len(data), err)
	}
}

func TestUnsortedResourcesKeepInputOrder(t *testing.T) {
	var resources []Resource
	for i, address := range []string{
		"kubernetes_manifest.z", "example_b.z", "example_a.z", "kubernetes_manifest.a", "example_b.a", "example_b.z", "kubernetes_manifest.z",
	} {
		typ, name, _ := strings.Cut(address, ".")
		r := Resource{ResourceName: name, Item: map[string]any{"row": i}}
		r.InstanceInfo = &tfcompat.InstanceInfo{Type: typ}
		r.InstanceState = &tfcompat.InstanceState{}
		resources = append(resources, r)
	}
	for sorted, order := range map[bool][]int{false: {1, 2, 4, 0, 3}, true: {2, 4, 1, 3, 0}} {
		var want []string
		for _, i := range order {
			r := resources[i]
			want = append(want, fmt.Sprintf("resource %q %q {\n  row = %d\n}\n", r.InstanceInfo.Type, r.ResourceName, i))
		}
		got, err := HclPrintResource(resources, nil, "hcl", sorted)
		if err != nil || string(got) != strings.Join(want, "\n") {
			t.Errorf("sorted=%t: unexpected order: %v\n%s", sorted, err, got)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestAlignedScalarResources(t *testing.T) {
	r := NewSimpleResource("id", "record", "example_entry", "example", nil)
	r.Item = map[string]any{"count": json.Number("9007199254740993"), "a": true, "caption": "text ☃", "ref": "${example_entry.parent.id}"}
	data, err := HclPrintResource([]Resource{r}, nil, "hcl", true)
	if err != nil || !bytes.Equal(data, hclwrite.Format(data)) || !strings.Contains(string(data), "9007199254740993") {
		t.Fatalf("incorrect scalar formatting: %v\n%s", err, data)
	}
	if _, diags := hclsyntax.ParseConfig(data, "entry.tf", hcl.InitialPos); diags.HasErrors() {
		t.Fatal(diags)
	}
}
