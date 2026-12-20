// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	terraformerVersion "github.com/chenrui333/terraformer/version"
)

func TestImportPlanRemovedProviders(t *testing.T) {
	for _, tc := range []struct {
		provider string
		version  string
		want     string
	}{
		{"metal", "0.13.17", "removed"},
		{"alicloud", "0.13.17", "removed"},
		{"gmailfilter", "0.14.0", "removed"},
		{"gmailfilter", terraformerVersion.Version, "removed"},
		{"metal", terraformerVersion.Version, "removed"},
		{"alicloud", terraformerVersion.Version, "removed"},
		{"unknown", terraformerVersion.Version, "unsupported provider"},
		{"github", "0.13.17", "planfile version did not match"},
	} {
		t.Run(tc.provider+"/"+tc.version, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "plan.json")
			data, err := json.Marshal(ImportPlan{Provider: tc.provider, Version: tc.version, Args: []string{"private-argument"}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}

			cmd := newCmdPlanImporter(ImportOptions{})
			err = cmd.RunE(cmd, []string{path})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("import plan error = %v, want %q", err, tc.want)
			}
			if tc.want == "removed" {
				for _, part := range []string{tc.provider, tc.version, "use the exact Terraformer"} {
					if !strings.Contains(err.Error(), part) {
						t.Errorf("missing %q in recovery guidance: %v", part, err)
					}
				}
			}
			if strings.Contains(err.Error(), "private-argument") {
				t.Error("import error exposed plan arguments")
			}
		})
	}
}
