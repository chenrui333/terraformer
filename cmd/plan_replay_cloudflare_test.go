//go:build !tfm_select || tfm_cloudflare

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

func TestReplayRequiresExplicitSavedSelection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		selection []string
		wantErr   bool
	}{
		{"missing", nil, true},
		{"empty", []string{}, true},
		{"partial", []string{"dns"}, true},
		{"expanded wildcard", []string{"settings", "dns"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := t.TempDir()
			row := terraformutils.NewResource("one", "original", "cloudflare_record", "cloudflare", map[string]string{"id": "one"}, nil, nil)
			row.ResourceName = "renamed"
			row.Item = map[string]interface{}{"name": "example.org"}
			// Before ProviderSource was recorded, ordinary plans only carried the
			// Terraformer version and provider name. Preserve edited labels.
			plan := ImportPlan{
				Provider: "cloudflare", Version: version.Version,
				Options:          ImportOptions{Resources: tc.selection, PathOutput: out, PathPattern: DefaultPathPattern, State: "local", Output: "hcl"},
				ImportedResource: map[string][]terraformutils.Resource{"dns": {row}, "settings": nil},
			}
			run := &importRun{}
			root := newCmdRoot(run)
			root.SetArgs([]string{"import", "plan", writeReplayPlan(t, plan)})
			err := root.Execute()
			if (err != nil) != tc.wantErr || run.report == nil || run.report.HasFailures() != tc.wantErr {
				t.Fatalf("replay error = %v, report = %+v", err, run.report)
			}
			if tc.wantErr {
				entries, err := os.ReadDir(out)
				if err != nil || len(entries) != 0 || run.report.Summary().ResourcesImport != 0 {
					t.Fatalf("partial replay published output: %v, %v", entries, err)
				}
				return
			}
			var state terraformutils.TfStateV4
			if err := json.Unmarshal(savedFile(t, filepath.Join(out, "cloudflare", "dns", "terraform.tfstate")), &state); err != nil {
				t.Fatal(err)
			}
			if len(state.Resources) != 1 || state.Resources[0].Name != "renamed" || run.report.Summary().ResourcesImport != 1 {
				t.Fatalf("unexpected replayed state: %+v", state.Resources)
			}
			for _, event := range run.report.Events {
				if event.ResourceID != "" && event.ResourceID != "cloudflare_record.renamed" {
					t.Fatalf("reported a different address from the published state: %s", event.ResourceID)
				}
			}
		})
	}
}
