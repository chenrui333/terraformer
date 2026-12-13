// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"io/fs"
	"path/filepath"
	"reflect"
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
			snapshot := func() map[string][]byte {
				files := map[string][]byte{}
				for _, root := range []string{plan.Options.PathOutput, planDir} {
					err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
						if err == nil && !entry.IsDir() {
							files[path] = savedFile(t, path)
						}
						return err
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				return files
			}
			prior := snapshot()
			// Same total, but a missing row in one service and growth in another.
			plan.ImportedResource["svc"] = plan.ImportedResource["svc"][:1]
			plan.ImportedResource["other"] = append(plan.ImportedResource["other"], replayResource("4", "four", "sample_other"))
			for _, err := range []error{ImportFromPlan(provider, plan), ExportPlanFile(plan, planDir, "plan.json")} {
				if err == nil || !strings.Contains(err.Error(), "svc") || !strings.Contains(err.Error(), "2 to 1") {
					t.Errorf("partial inventory did not identify the reduction: %v", err)
				}
			}
			if !reflect.DeepEqual(prior, snapshot()) {
				t.Error("partial publication changed destination files")
			}
		})
	}
}
