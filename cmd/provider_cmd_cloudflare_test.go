//go:build !tfm_select || tfm_cloudflare

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestReplayReportIdentifiesFailedService(t *testing.T) {
	for _, name := range []string{"dns", "unknown"} {
		dir := t.TempDir()
		plan := &ImportPlan{
			Provider: "cloudflare",
			Options: ImportOptions{
				Resources: []string{name}, PathOutput: dir, PathPattern: DefaultPathPattern, Output: "hcl", State: "local",
			},
			ImportedResource: map[string][]terraformutils.Resource{name: {}},
		}
		if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
			t.Fatal(err)
		}
		run := &importRun{}
		root := newCmdRoot(run)
		root.SetArgs([]string{"import", "plan", filepath.Join(dir, "plan.json")})
		err := root.Execute()
		if (err != nil) != (name == "unknown") {
			t.Fatalf("%s replay: %v", name, err)
		}
		if run.report == nil || run.report.EventCount() != 1 || run.report.Events[0].Service != name || run.report.HasFailures() != (err != nil) {
			t.Fatalf("incorrect replay report for %s: %+v", name, run.report)
		}
	}
}

func TestCloudflareProviderCommandRegistration(t *testing.T) {
	provider := newCloudflareProvider()
	if provider.GetName() != "cloudflare" {
		t.Fatalf("provider name = %q, want cloudflare", provider.GetName())
	}
	if _, ok := provider.GetSupportedService()["access"]; !ok {
		t.Fatal("Cloudflare access service is not registered")
	}
	if _, ok := provider.GetSupportedService()["settings"]; !ok {
		t.Fatal("Cloudflare settings service is not registered")
	}

	cmd := importerSubcommand(t, "cloudflare")
	if cmd.PersistentFlags().Lookup("resources") == nil {
		t.Fatal("Cloudflare command missing resources flag")
	}
	if cmd.PersistentFlags().Lookup("filter") == nil {
		t.Fatal("Cloudflare command missing filter flag")
	}

	if _, ok := providerGenerators()["cloudflare"]; !ok {
		t.Fatal("Cloudflare provider generator is not registered")
	}
}
