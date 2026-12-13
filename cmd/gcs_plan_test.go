// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/providers/gcp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestImportFromPlanRejectsConflictingGCSOwnershipBeforeWrites(t *testing.T) {
	p := &gcp.GCPProvider{}
	if err := p.Init([]string{"global", "fixture"}); err != nil {
		t.Fatal(err)
	}
	output := t.TempDir()
	state := filepath.Join(output, "terraform.tfstate")
	original, err := terraformutils.PrintTfState([]terraformutils.Resource{
		terraformutils.NewResource("demo", "demo", "google_storage_bucket_iam_binding", "google", map[string]string{
			"bucket": "demo", "role": "roles/storage.objectViewer", "members.#": "1", "members.0": "allUsers",
		}, nil, nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, original, 0o600); err != nil {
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
	if got, err := os.ReadFile(state); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("legacy state changed: %s, %v", got, err)
	}
	if entries, err := os.ReadDir(output); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected output: %v, %v", entries, err)
	}
}

func TestGCSPlanExportRejectsInvalidOwnership(t *testing.T) {
	mapping := terraformutils.NewProvidersMapping(&gcp.GCPProvider{})
	provider := mapping.AddServiceToProvider("gcs")
	args := []string{"global", "fixture"}
	if err := provider.Init(args); err != nil {
		t.Fatal(err)
	}
	if err := provider.InitService("gcs", false); err != nil {
		t.Fatal(err)
	}
	provider.GetService().SetResources([]terraformutils.Resource{
		terraformutils.NewSimpleResource("demo", "demo", "google_storage_bucket_iam_policy", "google", nil),
	})
	mapping.ProcessResources(false)
	options := ImportOptions{Plan: true, PathPattern: "{output}", PathOutput: t.TempDir()}
	report := importreport.New()
	err := importFromPlan(mapping, options, args, report, 0)
	if err == nil || !strings.Contains(err.Error(), "docs/gcp.md") || !report.HasFailures() {
		t.Fatalf("expected reported migration error, got %v", err)
	}
	if entries, err := os.ReadDir(options.PathOutput); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected plan output: %v, %v", entries, err)
	}
}
