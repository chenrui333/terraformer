// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/providers/gcp"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestImportFromPlanRejectsConflictingGCSOwnershipBeforeWrites(t *testing.T) {
	p := &gcp.GCPProvider{}
	if err := p.Init([]string{"global", "fixture"}); err != nil {
		t.Fatal(err)
	}
	output := t.TempDir()
	state := filepath.Join(output, "terraform.tfstate")
	const original = `{"version":4,"resources":[{"type":"google_storage_bucket_iam_binding"}]}`
	if err := os.WriteFile(state, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := &ImportPlan{
		Options: ImportOptions{PathPattern: "{output}", PathOutput: output, Output: "hcl"},
		ImportedResource: map[string][]terraformutils.Resource{"gcs": {
			terraformutils.NewSimpleResource("demo", "demo", "google_storage_bucket_iam_policy", "google", nil),
			terraformutils.NewSimpleResource("demo", "demo", "google_storage_bucket_iam_member", "google", nil),
		}},
	}
	if err := ImportFromPlan(p, plan); err == nil || !strings.Contains(err.Error(), "docs/gcp.md") {
		t.Fatalf("expected migration guidance, got %v", err)
	}
	if got, err := os.ReadFile(state); err != nil || string(got) != original {
		t.Fatalf("legacy state changed: %s, %v", got, err)
	}
	if entries, err := os.ReadDir(output); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected output: %v, %v", entries, err)
	}
}
