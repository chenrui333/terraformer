// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"
)

type connectedProvider struct{ outputTestProvider }

func (*connectedProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"child": {"parents": {"triggers_replace", "id", "input", "output"}, "absent": {"other", "id"}},
	}
}

func TestRemoteStateLocal(t *testing.T) {
	provider := &connectedProvider{outputTestProvider{testProvider{name: "terraform"}}}
	for _, format := range []string{"hcl", "json"} {
		for _, tc := range []struct {
			name, pattern, label, statePath string
			connect                         bool
		}{
			{"split", "{output}/child/{service}/deep", "parents", "../../parents/deep/terraform.tfstate", true},
			{"merged", "{output}/merged/", "local", "terraform.tfstate", true},
			{"disabled", DefaultPathPattern, "", "", false},
		} {
			t.Run(format+"/"+tc.name, func(t *testing.T) {
				options := ImportOptions{PathOutput: t.TempDir(), PathPattern: tc.pattern, Output: format, Connect: tc.connect, Compact: true}
				parent := terraformutils.NewResource("parent-id", "parent", "terraform_data", "terraform", map[string]string{"id": "parent-id", "output": "payload"}, nil, nil)
				parent.Item = map[string]interface{}{"input": "payload"}
				child := terraformutils.NewSimpleResource("internal-only", "child", "terraform_data", "terraform", nil)
				child.Item = map[string]interface{}{"input": "payload", "triggers_replace": "parent-id"}
				plan := &ImportPlan{Options: options, ImportedResource: map[string][]terraformutils.Resource{"child": {child}, "parents": {parent}}}
				if err := ImportFromPlan(provider, plan); err != nil {
					t.Fatal(err)
				}
				path := Path(tc.pattern, provider.GetName(), "child", options.PathOutput)
				parentPath := Path(tc.pattern, provider.GetName(), "parents", options.PathOutput)
				ext := terraformoutput.GetFileExtension(format)
				variables := filepath.Join(path, "variables."+ext)
				body := string(readRenderedFile(t, filepath.Join(path, "resources."+ext)))
				if !tc.connect {
					if _, err := os.Stat(variables); !os.IsNotExist(err) || strings.Contains(body, "terraform_remote_state") {
						t.Fatalf("connection generated when disabled: %v\n%s", err, body)
					}
				} else {
					checkRemoteState(t, variables, tc.label, "local", map[string]string{"path": tc.statePath})
					for _, key := range []string{"id", "output"} {
						want := "${data.terraform_remote_state." + tc.label + ".outputs.terraform_data_tfer--parent_" + key + "}"
						if !strings.Contains(body, want) {
							t.Errorf("missing %s in %s", want, body)
						}
					}
				}
				var state terraformutils.TfStateV4
				if err := json.Unmarshal(readRenderedFile(t, filepath.Join(parentPath, "terraform.tfstate")), &state); err != nil {
					t.Fatal(err)
				}
				if state.Outputs["terraform_data_tfer--parent_output"].Value != "payload" || state.Outputs["terraform_data_tfer--parent_id"].Value != "parent-id" || len(state.Outputs) != 2 {
					t.Errorf("wrong outputs: %+v", state.Outputs)
				}
				// terraform_data and terraform_remote_state are built in; omit the synthetic provider requirement.
				if err := os.Remove(filepath.Join(path, "provider."+ext)); err != nil {
					t.Fatal(err)
				}
				t.Run("validate", func(t *testing.T) { validateOffline(t, path) })
			})
		}
	}
}

func TestRemoteStateGCS(t *testing.T) {
	provider := &connectedProvider{outputTestProvider{testProvider{name: "terraform"}}}
	for _, format := range []string{"hcl", "json"} {
		for _, service := range []string{"child", ""} {
			t.Run(format+"/"+service, func(t *testing.T) {
				dir := t.TempDir()
				options := ImportOptions{PathPattern: "{output}/{service}/deep/", PathOutput: "child", State: "bucket", Bucket: "gs://example-state", Output: format, Connect: true}
				label, prefix := "parents", "child/parents/deep"
				if service == "" {
					options.PathPattern = "{output}/merged/"
					label, prefix = "local", "child/merged"
				}
				path := Path(options.PathPattern, provider.GetName(), service, options.PathOutput)
				if err := writeConnectionFiles(provider, service, options, map[string][]terraformutils.Resource{"parents": {}}, path, dir); err != nil {
					t.Fatal(err)
				}
				ext := terraformoutput.GetFileExtension(format)
				backend := readRenderedFile(t, filepath.Join(dir, "bucket."+ext))
				if !strings.Contains(string(backend), strings.TrimSuffix(path, "/")) {
					t.Fatalf("backend doesn't use final prefix: %s", backend)
				}
				checkRemoteState(t, filepath.Join(dir, "variables."+ext), label, "gcs", map[string]string{"bucket": "example-state", "prefix": prefix})
				t.Run("validate", func(t *testing.T) { validateOffline(t, dir) })
			})
		}
	}
}

func readRenderedFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func checkRemoteState(t *testing.T, path, label, backend string, settings map[string]string) {
	t.Helper()
	parser := hclparse.NewParser()
	parse := parser.ParseHCLFile
	if strings.HasSuffix(path, ".json") {
		parse = parser.ParseJSONFile
	}
	file, diags := parse(path)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	content, diags := file.Body.Content(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "data", LabelNames: []string{"type", "name"}}}})
	if diags.HasErrors() || len(content.Blocks) != 1 {
		t.Fatalf("expected one labeled data source: %v", diags)
	}
	block := content.Blocks[0]
	if block.Labels[0] != "terraform_remote_state" || block.Labels[1] != label {
		t.Fatalf("unexpected labels: %v", block.Labels)
	}
	attrs, diags := block.Body.JustAttributes()
	if diags.HasErrors() || attrs["backend"] == nil || attrs["config"] == nil {
		t.Fatalf("missing backend/config arguments: %v", diags)
	}
	got, diags := attrs["backend"].Expr.Value(nil)
	if diags.HasErrors() || !got.RawEquals(cty.StringVal(backend)) {
		t.Fatalf("backend = %s: %v", got.GoString(), diags)
	}
	config, diags := attrs["config"].Expr.Value(nil)
	if diags.HasErrors() || !config.Type().IsObjectType() || config.LengthInt() != len(settings) {
		t.Fatalf("config = %s: %v", config.GoString(), diags)
	}
	for key, want := range settings {
		if !config.AsValueMap()[key].RawEquals(cty.StringVal(want)) {
			t.Errorf("config.%s: want %q in %s", key, want, config.GoString())
		}
	}
}

func validateOffline(t *testing.T, path string) {
	t.Helper()
	var tools []string
	if terraform, err := exec.LookPath("terraform"); err == nil {
		tools = append(tools, terraform)
	}
	if os.Getenv("TERRAFORMER_TOFU_TEST") == "1" {
		tools = append(tools, "tofu")
	}
	if len(tools) == 0 {
		t.Skip("terraform CLI unavailable; skipping offline validation")
	}
	for _, tool := range tools {
		cmd := exec.CommandContext(t.Context(), tool, "validate", "-no-color")
		cmd.Dir = path
		cmd.Env = append(os.Environ(), "CHECKPOINT_DISABLE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s validate: %v\n%s", tool, err, out)
		}
	}
}

func TestPlanRenderNumberPrecision(t *testing.T) {
	dir := t.TempDir()
	resource := terraformutils.NewSimpleResource("id", "large", "terraform_data", "terraform", nil)
	resource.InstanceState.Meta = map[string]interface{}{"schema_version": 7}
	resource.Item = map[string]interface{}{"input": int64(9007199254740993)}
	if err := ExportPlanFile(&ImportPlan{ImportedResource: map[string][]terraformutils.Resource{"data": {resource}}}, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	plan, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	resources := plan.ImportedResource["data"]
	if got := terraformutils.NewTfState(resources).Resources[0].Instances[0].SchemaVersion; got != 7 {
		t.Errorf("schema version = %d, want 7", got)
	}
	for _, format := range []string{"hcl", "json"} {
		body, err := terraformutils.HclPrintResource(resources, nil, format, true)
		if err != nil || !strings.Contains(string(body), "9007199254740993") {
			t.Errorf("%s lost numeric precision: %v\n%s", format, err, body)
		}
	}
}
