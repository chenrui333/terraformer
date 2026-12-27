// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/zclconf/go-cty/cty"
)

func TestReplayStateBytesMatchExistingManifest(t *testing.T) {
	typed := NewSimpleResource("one", "one", "aws_vpc", "aws", nil)
	typed.InstanceState.TypedAttributes = json.RawMessage(`{"id":"one","tags":{"name":"<a>&b","other":null}}`)
	typed.InstanceState.Private = []byte("opaque")
	typed.InstanceState.Identity = &tfcompat.ResourceIdentity{Version: 2}
	typed.InstanceState.Identity.Data.Value = cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal("primary")})
	typed.Outputs = Outputs{
		{"z<&>", tfcompat.OutputState{Value: map[string]any{"list": []string{"a", "b"}}, Type: "object", Sensitive: true}},
		{"a", tfcompat.OutputState{Value: json.Number("9007199254740993")}},
	}
	flat := NewSimpleResource("two", "two", "aws_vpc", "aws", nil)
	other := NewSimpleResource("other", "other", "cloudflare_zone", "cloudflare", nil)
	// The last output in input order wins, even when address sorting reverses it.
	other.Outputs = Outputs{{"a", tfcompat.OutputState{Value: false, Sensitive: true}}}
	for _, rows := range [][]Resource{nil, {flat}, {other, flat, typed}} {
		var previous bytes.Buffer
		encoder := json.NewEncoder(&previous)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(NewTfState(rows)); err != nil {
			t.Fatal(err)
		}
		got, err := PrintTfState(rows)
		if err != nil {
			t.Fatal(err)
		}
		var streamed bytes.Buffer
		if err := WriteTfState(t.Context(), &streamed, rows); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, previous.Bytes()) || !bytes.Equal(streamed.Bytes(), got) {
			t.Fatal("unchanged replay would invalidate the published state digest")
		}
	}
}

func TestMaterializedStateIndependentSensitiveAttributes(t *testing.T) {
	r := NewSimpleResource("one", "one", "aws_vpc", "aws", nil)
	r.InstanceState.TypedAttributes = json.RawMessage(`{"id":"one"}`)
	other := NewSimpleResource("two", "two", "aws_vpc", "aws", nil)
	other.InstanceState.TypedAttributes = json.RawMessage(`{"id":"two"}`)
	state := NewTfState([]Resource{r, other})
	first := state.Resources[0].Instances[0].SensitiveAttributes
	*first = append(*first, "secret")
	if len(*state.Resources[1].Instances[0].SensitiveAttributes) != 0 {
		t.Fatal("changing one resource's sensitive paths changed another")
	}
}

func TestWriteTfStateErrors(t *testing.T) {
	r := NewSimpleResource("one", "one", "aws_vpc", "aws", nil)
	rows := []Resource{r}
	reader, writer := io.Pipe()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if err := WriteTfState(t.Context(), writer, rows); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("flush error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var dst bytes.Buffer
	if err := WriteTfState(ctx, &dst, rows); !errors.Is(err, context.Canceled) || dst.Len() != 0 {
		t.Fatalf("canceled write produced %d bytes, err=%v", dst.Len(), err)
	}
	r.InstanceState.TypedAttributes = json.RawMessage(`{"incomplete":`)
	if err := WriteTfState(t.Context(), io.Discard, rows); err == nil {
		t.Fatal("streamed malformed typed attributes")
	}
}

func BenchmarkPrintTfState(b *testing.B) {
	for _, n := range []int{1000, 10000, 100000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			resources := make([]Resource, n)
			for i := range resources {
				id := strconv.Itoa(i)
				r := NewSimpleResource(id, "record_"+id, "cloudflare_dns_record", "cloudflare", nil)
				r.InstanceState.TypedAttributes = json.RawMessage(`{"id":"` + id + `","name":"item` + id + `.example.org","type":"A","content":"192.0.2.1"}`)
				resources[i] = r
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := PrintTfState(resources); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestPrintTfStateWritesV4ProviderSourceState(t *testing.T) {
	stateBytes := testStateBytes(t)

	var state map[string]interface{}
	if err := json.Unmarshal(stateBytes, &state); err != nil {
		t.Fatal(err)
	}

	if got := int(state["version"].(float64)); got != 4 {
		t.Fatalf("state version = %d, want 4", got)
	}
	if got := state["terraform_version"].(string); got != tfStateTerraformVersion {
		t.Fatalf("terraform version = %q, want %q", got, tfStateTerraformVersion)
	}
	outputs := state["outputs"].(map[string]interface{})
	output := outputs["aws_vpc_main_id"].(map[string]interface{})
	if got := output["value"].(string); got != "vpc-123" {
		t.Fatalf("output value = %q, want %q", got, "vpc-123")
	}

	resources := state["resources"].([]interface{})
	if len(resources) != 1 {
		t.Fatalf("resource count = %d, want 1", len(resources))
	}
	gotResource := resources[0].(map[string]interface{})
	if got := gotResource["provider"].(string); got != "provider[\"registry.terraform.io/hashicorp/aws\"]" {
		t.Fatalf("provider address = %q", got)
	}
	if got := gotResource["type"].(string); got != "aws_vpc" {
		t.Fatalf("resource type = %q, want %q", got, "aws_vpc")
	}
	if got := gotResource["name"].(string); got != "tfer--main" {
		t.Fatalf("resource name = %q, want %q", got, "tfer--main")
	}

	instances := gotResource["instances"].([]interface{})
	instance := instances[0].(map[string]interface{})
	if got := int(instance["schema_version"].(float64)); got != 2 {
		t.Fatalf("schema version = %d, want 2", got)
	}
	if _, ok := instance["attributes_flat"]; ok {
		t.Fatal("state instance contains legacy attributes_flat")
	}
	attributes := instance["attributes"].(map[string]interface{})
	if got := attributes["id"].(string); got != "vpc-123" {
		t.Fatalf("id attribute = %q, want %q", got, "vpc-123")
	}
	if got := attributes["enable_dns_hostnames"].(bool); !got {
		t.Fatal("enable_dns_hostnames = false, want true")
	}
	tags := attributes["tags"].(map[string]interface{})
	if got := tags["env"].(string); got != "test" {
		t.Fatalf("tags.env = %q, want %q", got, "test")
	}
	sensitiveAttributes := instance["sensitive_attributes"].([]interface{})
	if len(sensitiveAttributes) != 0 {
		t.Fatalf("sensitive attributes = %v, want empty", sensitiveAttributes)
	}
}

func TestPrintTfStateFallsBackToAttributesFlat(t *testing.T) {
	resource := NewResource(
		"vpc-123",
		"main",
		"aws_vpc",
		"aws",
		map[string]string{"cidr_block": "10.0.0.0/16"},
		nil,
		nil,
	)
	resource.InstanceState.Meta = map[string]interface{}{"schema_version": 2}

	stateBytes, err := PrintTfState([]Resource{resource})
	if err != nil {
		t.Fatal(err)
	}

	var state map[string]interface{}
	if err := json.Unmarshal(stateBytes, &state); err != nil {
		t.Fatal(err)
	}

	resources := state["resources"].([]interface{})
	gotResource := resources[0].(map[string]interface{})
	instances := gotResource["instances"].([]interface{})
	instance := instances[0].(map[string]interface{})

	if _, ok := instance["attributes"]; ok {
		t.Fatal("state instance contains typed attributes, want attributes_flat fallback")
	}
	attributesFlat := instance["attributes_flat"].(map[string]interface{})
	if got := attributesFlat["id"].(string); got != "vpc-123" {
		t.Fatalf("id attribute = %q, want %q", got, "vpc-123")
	}
	if got := attributesFlat["cidr_block"].(string); got != "10.0.0.0/16" {
		t.Fatalf("cidr_block attribute = %q, want %q", got, "10.0.0.0/16")
	}
	if _, ok := instance["sensitive_attributes"]; ok {
		t.Fatal("state instance contains sensitive_attributes for flat fallback")
	}
}

func TestPrintTfStatePreservesManifestObjectTypedAttribute(t *testing.T) {
	resource := NewSimpleResource(
		"apiVersion=example.com/v1,kind=Widget,name=sample",
		"example.com/v1/Widget/sample",
		"kubernetes_manifest",
		"kubernetes",
		nil,
	)
	resource.InstanceState.TypedAttributes = json.RawMessage("{\"object\":{\"value\":{\"kind\":\"Widget\"},\"type\":[\"object\",{\"kind\":\"string\"}]}}")

	stateBytes, err := PrintTfState([]Resource{resource})
	if err != nil {
		t.Fatal(err)
	}

	var state map[string]interface{}
	if err := json.Unmarshal(stateBytes, &state); err != nil {
		t.Fatal(err)
	}
	resources := state["resources"].([]interface{})
	gotResource := resources[0].(map[string]interface{})
	instances := gotResource["instances"].([]interface{})
	instance := instances[0].(map[string]interface{})
	attributes := instance["attributes"].(map[string]interface{})
	object, ok := attributes["object"].(map[string]interface{})
	if !ok {
		t.Fatalf("object attribute type = %T, want map[string]interface{}", attributes["object"])
	}
	if value, _ := object["value"].(map[string]any); value["kind"] != "Widget" || object["type"] == nil {
		t.Fatalf("object = %v, want its value and type", object)
	}
}

func TestConvertTypedStatePreservesCurrentTypedAttributes(t *testing.T) {
	resource := NewResource(
		"kind-lemur",
		"example",
		"random_pet",
		"random",
		nil,
		nil,
		nil,
	)
	value := cty.ObjectVal(map[string]cty.Value{
		"id":        cty.StringVal("kind-lemur"),
		"length":    cty.NumberIntVal(2),
		"separator": cty.StringVal("-"),
	})
	resource.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(value, value.Type(), 0)
	originalTypedAttributes := append([]byte(nil), resource.InstanceState.TypedAttributes...)

	if err := resource.ConvertTypedState(nil); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(resource.InstanceState.TypedAttributes, originalTypedAttributes) {
		t.Fatalf("typed attributes were re-derived: got %s, want %s", resource.InstanceState.TypedAttributes, originalTypedAttributes)
	}
}

func TestPrintTfStateCanBeListedByTerraformCLI(t *testing.T) {
	var tools []string
	if terraformPath, err := exec.LookPath("terraform"); err == nil {
		tools = append(tools, terraformPath)
	}
	if os.Getenv("TERRAFORMER_TOFU_TEST") == "1" {
		tools = append(tools, "tofu")
	}
	if len(tools) == 0 {
		t.Skip("terraform CLI not found")
	}

	statePath := filepath.Join(t.TempDir(), "terraform.tfstate")
	if err := os.WriteFile(statePath, testStateBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tool := range tools {
		cmd := exec.CommandContext(t.Context(), tool, "state", "list", "-state="+statePath)
		cmd.Dir = filepath.Dir(statePath)
		cmd.Env = append(os.Environ(), "CHECKPOINT_DISABLE=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s state list failed: %s\n%s", tool, err, out)
		}
		if got := strings.TrimSpace(string(out)); got != "aws_vpc.tfer--main" {
			t.Fatalf("%s state list = %q, want %q", tool, got, "aws_vpc.tfer--main")
		}
	}
}

func TestPrintTfStateCanPlanWithTerraformCLI(t *testing.T) {
	if os.Getenv("TERRAFORMER_TFSTATE_PLAN_TEST") == "" {
		t.Skip("set TERRAFORMER_TFSTATE_PLAN_TEST to run provider-backed plan check")
	}
	terraformPath, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("terraform CLI not found")
	}

	resource := NewResource(
		"kind-lemur",
		"example",
		"random_pet",
		"random",
		nil,
		nil,
		nil,
	)
	value := cty.ObjectVal(map[string]cty.Value{
		"id":        cty.StringVal("kind-lemur"),
		"keepers":   cty.NullVal(cty.Map(cty.String)),
		"length":    cty.NumberIntVal(2),
		"prefix":    cty.NullVal(cty.String),
		"separator": cty.StringVal("-"),
	})
	resource.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(value, value.Type(), 0)

	testDir := t.TempDir()
	stateBytes, err := PrintTfState([]Resource{resource})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testDir, "terraform.tfstate"), stateBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	mainTF := []byte(`terraform {
  required_version = ">= 1.9, < 1.15"
  required_providers {
    random = {
      source = "hashicorp/random"
      version = "3.7.2"
    }
  }
}

resource "random_pet" "tfer--example" {
  length    = 2
  separator = "-"
}
`)
	if err := os.WriteFile(filepath.Join(testDir, "main.tf"), mainTF, 0o600); err != nil {
		t.Fatal(err)
	}

	initOut, err := exec.Command(terraformPath, "-chdir="+testDir, "init", "-backend=false", "-input=false", "-no-color").CombinedOutput()
	if err != nil {
		t.Fatalf("terraform init failed: %s\n%s", err, initOut)
	}
	planOut, err := exec.Command(terraformPath, "-chdir="+testDir, "plan", "-refresh=false", "-input=false", "-no-color", "-detailed-exitcode").CombinedOutput()
	if err != nil {
		t.Fatalf("terraform plan failed: %s\n%s", err, planOut)
	}
}

func testStateBytes(t *testing.T) []byte {
	t.Helper()

	resource := NewResource(
		"vpc-123",
		"main",
		"aws_vpc",
		"aws",
		map[string]string{"cidr_block": "10.0.0.0/16"},
		nil,
		nil,
	)
	value := cty.ObjectVal(map[string]cty.Value{
		"cidr_block":           cty.StringVal("10.0.0.0/16"),
		"enable_dns_hostnames": cty.BoolVal(true),
		"id":                   cty.StringVal("vpc-123"),
		"tags": cty.MapVal(map[string]cty.Value{
			"env": cty.StringVal("test"),
		}),
	})
	resource.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(value, value.Type(), 2)
	resource.Outputs = Outputs{{"aws_vpc_main_id", tfcompat.OutputState{Type: "string", Value: "vpc-123"}}}

	stateBytes, err := PrintTfState([]Resource{resource})
	if err != nil {
		t.Fatal(err)
	}
	return stateBytes
}

// Plans saved by any version keep an object, whatever holds it in memory.
func TestOutputsKeepSavedPlanFormat(t *testing.T) {
	type savedOutputs struct {
		Outputs map[string]*tfcompat.OutputState `json:",omitempty"`
	}
	type outputs struct {
		Outputs Outputs `json:",omitempty"`
	}
	for _, data := range []string{
		`{}`, `{"Outputs":null}`, `{"Outputs":{}}`,
		`{"Outputs":{"b<":{"Sensitive":true,"Type":"string","Value":"x&"},"a":{"Type":"","Value":9007199254740993},"c":{"Value":{"d":[1.50,null]}}}}`,
	} {
		var want savedOutputs
		var got outputs
		for _, dst := range []any{&want, &got} {
			dec := json.NewDecoder(strings.NewReader(data))
			dec.UseNumber()
			dec.DisallowUnknownFields()
			if err := dec.Decode(dst); err != nil {
				t.Fatal(err)
			}
		}
		if len(got.Outputs) != len(want.Outputs) {
			t.Errorf("%s: %d outputs, want %d", data, len(got.Outputs), len(want.Outputs))
		}
		for _, o := range got.Outputs {
			if w := want.Outputs[o.Name]; w == nil || !reflect.DeepEqual(*w, o.OutputState) {
				t.Errorf("%s: got %+v, want %+v", data, o, w)
			}
		}
		before, err := json.MarshalIndent(want, "", "\t")
		if err != nil {
			t.Fatal(err)
		}
		after, err := json.MarshalIndent(got, "", "\t")
		if err != nil || !bytes.Equal(before, after) {
			t.Errorf("saved as %s, want %s: %v", after, before, err)
		}
	}
	dec := json.NewDecoder(strings.NewReader(`{"Outputs":{"a":{"Unknown":1}}}`))
	dec.DisallowUnknownFields()
	if err := dec.Decode(new(outputs)); err == nil {
		t.Error("accepted an unknown output field")
	}
}
