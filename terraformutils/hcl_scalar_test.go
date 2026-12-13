// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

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

func TestScalarSectionForms(t *testing.T) {
	body := map[string]any{"name": "é", "enabled": true}
	for _, kind := range []string{"resource", "output"} {
		entry := body
		if kind == "resource" {
			entry = map[string]any{"example": body}
		}
		typed := map[string]any{kind: map[string]map[string]any{"sample": entry}}
		generic := map[string]any{kind: map[string]any{"sample": entry}}
		want, err := Print(typed, nil, "hcl", true)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, err := scalarHCL(generic, true)
		if !ok || err != nil || !bytes.Equal(got, want) || !bytes.Equal(got, hclwrite.Format(got)) {
			t.Fatalf("different %s output: %v\n%s\n%s", kind, err, got, want)
		}
	}
}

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
