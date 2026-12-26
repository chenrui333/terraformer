//go:build !tfm_select || tfm_cloudflare

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

func TestReplayRequiresExplicitSavedSelection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		selection []string
		wantError string
	}{
		{"missing", nil, "missing service selection"},
		{"empty", []string{}, "missing service selection"},
		{"partial", []string{"dns"}, `unselected service "settings"`},
		{"expanded wildcard", []string{"settings", "dns"}, ""},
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
			// Without a JSON report, only the number of resources is recorded.
			root.SetArgs([]string{"import", "plan", writeReplayPlan(t, plan), "--report", filepath.Join(t.TempDir(), "report.json")})
			err := root.Execute()
			wantFailure := tc.wantError != ""
			if (err != nil) != wantFailure || run.report == nil || run.report.HasFailures() != wantFailure {
				t.Fatalf("replay error = %v, report = %+v", err, run.report)
			}
			if wantFailure {
				if !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("expected %q, got %v", tc.wantError, err)
				}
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
