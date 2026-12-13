// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestNonemptyPartialReplacement(t *testing.T) {
	for _, pattern := range []string{DefaultPathPattern, "{output}"} {
		t.Run(pattern, func(t *testing.T) {
			provider, plan, _ := replayFixture(t)
			plan.Options.PathPattern = pattern
			plan.Options.Resources = []string{"svc", "other"}
			plan.ImportedResource["svc"] = append(plan.ImportedResource["svc"], replayResource("2", "two", "sample_record"))
			plan.ImportedResource["other"] = []terraformutils.Resource{replayResource("3", "three", "sample_other")}
			if err := ImportFromPlan(provider, plan); err != nil {
				t.Fatal(err)
			}
			planDir := t.TempDir()
			if err := ExportPlanFile(plan, planDir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			prior := map[string][]byte{}
			for _, name := range []string{"svc", "other"} {
				dir := Path(pattern, provider.GetName(), name, plan.Options.PathOutput)
				path := filepath.Join(dir, "terraform.tfstate")
				prior[path] = savedFile(t, path)
			}
			planPath := filepath.Join(planDir, "plan.json")
			prior[planPath] = savedFile(t, planPath)
			// Same total, but a missing row in one service and growth in another.
			plan.ImportedResource["svc"] = plan.ImportedResource["svc"][:1]
			plan.ImportedResource["other"] = append(plan.ImportedResource["other"], replayResource("4", "four", "sample_other"))
			for _, err := range []error{ImportFromPlan(provider, plan), ExportPlanFile(plan, planDir, "plan.json")} {
				if err == nil || !strings.Contains(err.Error(), "svc") || !strings.Contains(err.Error(), "2 to 1") {
					t.Errorf("partial inventory did not identify the reduction: %v", err)
				}
			}
			for path, original := range prior {
				if !bytes.Equal(original, savedFile(t, path)) {
					t.Errorf("partial publication changed %s", path)
				}
			}
		})
	}
}
