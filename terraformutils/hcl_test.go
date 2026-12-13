// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"encoding/json"
	"log"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"
)

func TestDuplicateResourceDiagnosticsOmitAttributeValues(t *testing.T) {
	var diagnostics bytes.Buffer
	previousOutput := log.Writer()
	log.SetOutput(&diagnostics)
	t.Cleanup(func() { log.SetOutput(previousOutput) })

	for _, resourceType := range []string{"example_resource", "kubernetes_manifest"} {
		t.Run(resourceType, func(t *testing.T) {
			diagnostics.Reset()
			resource := NewSimpleResource("id", "same-name", resourceType, "test", nil)
			resource.Item = map[string]interface{}{
				"password": "sensitive-diagnostic-marker",
				"manifest": map[string]interface{}{
					"apiVersion": "v1",
					"kind":       "Secret",
					"metadata":   map[string]interface{}{"name": "sample"},
				},
			}
			if _, err := HclPrintResource([]Resource{resource, resource}, map[string]interface{}{}, "hcl", true); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(diagnostics.String(), "sensitive-diagnostic-marker") {
				t.Fatal("duplicate-resource diagnostic disclosed an attribute value")
			}
			if !strings.Contains(diagnostics.String(), resourceType+"."+resource.ResourceName) {
				t.Fatal("duplicate-resource diagnostic lost the resource address")
			}
		})
	}
}

func TestPrintPreservesEscapedUnicodeText(t *testing.T) {
	for _, format := range []string{"json", "hcl"} {
		body, err := Print(map[string]string{"literal": `\u003cvalue\u003e`}, nil, format, true)
		if err != nil || !strings.Contains(string(body), `\\u003cvalue\\u003e`) {
			t.Errorf("%s changed literal backslashes: %v\n%s", format, err, body)
		}
	}
}

func TestPrintPreservesExpressionValues(t *testing.T) {
	input := map[string]interface{}{
		"large":    int64(-9007199254740993),
		"decimal":  json.Number("0.1234567890123456789"),
		"enabled":  true,
		"disabled": false,
		"literal":  "$${name} %%{value}",
	}
	want := map[string]cty.Value{
		"large":    cty.NumberIntVal(-9007199254740993),
		"decimal":  cty.MustParseNumberVal("0.1234567890123456789"),
		"enabled":  cty.True,
		"disabled": cty.False,
		"literal":  cty.StringVal("${name} %{value}"),
	}
	for _, format := range []string{"hcl", "json"} {
		data, err := Print(input, nil, format, true)
		if err != nil {
			t.Fatal(err)
		}
		parser := hclparse.NewParser()
		parse := parser.ParseHCL
		if format == "json" {
			parse = parser.ParseJSON
		}
		file, diags := parse(data, "values.tf")
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		attrs, diags := file.Body.JustAttributes()
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		for name, value := range want {
			got, diags := attrs[name].Expr.Value(&hcl.EvalContext{})
			if diags.HasErrors() || !got.RawEquals(value) {
				t.Errorf("%s %s = %s, want %s: %v", format, name, got.GoString(), value.GoString(), diags)
			}
		}
	}
}

func TestPrintPreservesExactNumbers(t *testing.T) {
	r := NewSimpleResource("id", "large", "example_data", "example", nil)
	r.Item = map[string]interface{}{
		"count_value": int64(9007199254740993),
		"definition":  "<<EOF\n{\"value\":9007199254740993}\nEOF",
		"text":        "<<TXT\nfirst\n\nlast\nTXT",
	}
	body, err := HclPrintResource([]Resource{r}, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(body), "9007199254740993") != 2 {
		t.Fatalf("integer changed in configuration or heredoc:\n%s", body)
	}
	if !strings.Contains(string(body), "first\n\nlast") {
		t.Fatalf("blank line lost inside heredoc:\n%s", body)
	}
}

func TestPrintResource(t *testing.T) {
	var resources []Resource
	var nested []map[string]interface{}
	nested = append(nested, mapI("field1", "egg"))
	importResource := prepare("ID1", "type1", map[string]string{
		"type1":                  "ID2",
		"map1.%":                 "1",
		"map1.foo":               "bar",
		"nested.#":               "1",
		"nested.0.map1.#":        "1",
		"nested.0.map1.0.field1": "egg",
		"nested2.#":              "1",
		"nested2.0.field1":       "spam",
		"nested2.0.map2.%":       "1",
		"nested2.0.map2.foo":     "bar",
	}, map[string]interface{}{
		"type1":   "ID2",
		"map1":    mapI("foo", "bar"),
		"nested":  mapI("map1", nested),
		"nested2": map[string]interface{}{"map2": mapI("bar", "foo"), "field1": "egg"},
	})
	resources = append(resources, importResource)
	providerData := map[string]interface{}{}
	output := "hcl"
	data, _ := HclPrintResource(resources, providerData, output, true)

	if strings.Count(string(data), "map1 = ") != 1 {
		t.Errorf("failed to parse data %s", string(data))
	}
	if strings.Count(string(data), "map2 = ") != 1 {
		t.Errorf("failed to parse data %s", string(data))
	}
}

func TestPrintManifestResourceKeepsNestedMapsRenderable(t *testing.T) {
	resource := NewSimpleResource(
		"apiVersion=example.com/v1,kind=Widget,namespace=default,name=sample",
		"example.com/v1/Widget/default/sample",
		"kubernetes_manifest",
		"kubernetes",
		nil,
	)
	resource.Item = map[string]interface{}{
		"field_manager": nil,
		"manifest": map[string]interface{}{
			"apiVersion": "example.com/v1",
			"kind":       "Widget",
			"metadata": map[string]interface{}{
				"annotations": map[string]interface{}{
					"${terraform.io/template}":  "literal ${FOO}",
					"%{terraform.io/directive}": "literal %{ if true }enabled%{ endif }",
					"if":                        "reserved",
					"kubernetes.io/description": "sample widget",
				},
				"name":      "sample",
				"namespace": "default",
				"labels": map[string]interface{}{
					"123abc": "numeric",
					"app":    "sample",
					"for":    "reserved",
				},
			},
			"spec": map[string]interface{}{
				"template": map[string]interface{}{
					"metadata": map[string]interface{}{
						"labels": map[string]interface{}{
							"app": "sample",
						},
					},
				},
				"versions": []interface{}{
					map[string]interface{}{
						"name": "v1",
						"schema": map[string]interface{}{
							"openAPIV3Schema": map[string]interface{}{
								"type": "object",
							},
						},
					},
					map[string]interface{}{
						"name": "v2",
						"schema": map[string]interface{}{
							"openAPIV3Schema": map[string]interface{}{
								"type": "object",
							},
						},
					},
				},
			},
		},
		"object": map[string]interface{}{
			"status": map[string]interface{}{
				"phase": "Ready",
			},
		},
		"timeouts": nil,
		"wait":     nil,
	}

	data, err := HclPrintResource([]Resource{resource}, map[string]interface{}{}, "hcl", true)
	if err != nil {
		t.Fatalf("HclPrintResource() error = %v", err)
	}
	output := string(data)
	for _, want := range []string{
		"manifest = {",
		"metadata = {",
		"labels = {",
		"template = {",
		"versions = [",
		"schema = {",
		"openAPIV3Schema = {",
		"\"123abc\" = \"numeric\"",
		"\"$${terraform.io/template}\" = \"literal $${FOO}\"",
		"\"%%{terraform.io/directive}\" = \"literal %%{ if true }enabled%%{ endif }\"",
		"\"for\" = \"reserved\"",
		"\"if\" = \"reserved\"",
		"\"kubernetes.io/description\" = \"sample widget\"",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("output does not contain %q:\n%s", want, output)
		}
	}
	for _, block := range []string{"manifest {", "schema {", "openAPIV3Schema {"} {
		if strings.Contains(output, block) {
			t.Fatalf("%s rendered as a block:\n%s", block, output)
		}
	}
	for _, unwanted := range []string{"object =", "status =", "field_manager =", "timeouts =", "wait ="} {
		if strings.Contains(output, unwanted) {
			t.Fatalf("%s was rendered:\n%s", unwanted, output)
		}
	}
	parser := hclparse.NewParser()
	if _, diagnostics := parser.ParseHCL(data, "generated.tf"); diagnostics.HasErrors() {
		t.Fatalf("generated HCL does not parse: %v\n%s", diagnostics.Error(), output)
	}
}
