// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	hcljson "github.com/hashicorp/hcl/v2/json"
)

func TestEscapeResourceLiterals(t *testing.T) {
	for _, want := range []string{"<<", "<<EOF\n${a}\nEOF\n", "${x} %{if x} $${already} %%{escaped}", "plain"} {
		resources := []Resource{NewResource("123", "rule", "test_rule", "test", map[string]string{"text": want}, nil, nil)}
		items := []any{want}
		resources[0].Item = map[string]any{"values": items}
		EscapeResourceLiterals(resources)
		if resources[0].InstanceState.Attributes["text"] != want {
			t.Fatal("escaped provider state instead of just configuration")
		}
		for _, format := range []string{"hcl", "json"} {
			out, err := HclPrintResource(resources, nil, format, true)
			if err != nil {
				t.Fatal(err)
			}
			var file *hcl.File
			var diags hcl.Diagnostics
			if format == "hcl" {
				file, diags = hclsyntax.ParseConfig(out, "test.tf", hcl.InitialPos)
			} else {
				file, diags = hcljson.Parse(out, "test.tf.json")
			}
			if diags.HasErrors() {
				t.Fatal(diags)
			}
			body, diags := file.Body.Content(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "resource", LabelNames: []string{"type", "name"}}}})
			if diags.HasErrors() || len(body.Blocks) != 1 {
				t.Fatalf("expected one resource: %s\n%s", diags, out)
			}
			attrs, diags := body.Blocks[0].Body.JustAttributes()
			if diags.HasErrors() || attrs["values"] == nil {
				t.Fatalf("missing values: %s\n%s", diags, out)
			}
			got, diags := attrs["values"].Expr.Value(&hcl.EvalContext{})
			if diags.HasErrors() || got.AsValueSlice()[0].AsString() != want {
				t.Fatalf("%s: expected %q, got %s: %s", format, want, got.GoString(), diags)
			}
		}
	}
}
