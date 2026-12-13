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

func TestLoadDatadogPlan(t *testing.T) {
	legacy := terraformutils.NewSimpleResource("old", "example", "datadog_integration_aws", "datadog", nil)
	for _, tc := range []struct {
		name, provider, revision, selected, imported string
		resources                                    []terraformutils.Resource
		want                                         string
	}{
		{"old selection", "datadog", "old", "integration_aws", "", nil, "integration_aws_account"},
		{"old wildcard", "datadog", "old", "*", "integration_aws_lambda_arn", nil, "integration_aws_account"},
		{"current wildcard", "datadog", version.Version, "*", "integration_aws_log_collection", nil, "integration_aws_account"},
		{"edited service key", "datadog", version.Version, "integration_aws_account", "integration_aws_account", []terraformutils.Resource{legacy}, "integration_aws_account"},
		{"removed importer", "datadog", "old", "*", "application_key", nil, "removed import support"},
		{"supported", "datadog", version.Version, "integration_aws_account", "service_account_application_key", nil, ""},
		{"ordinary version mismatch", "datadog", "old", "monitor", "monitor", nil, "version did not match"},
		{"unrelated provider", "other", version.Version, "application_key", "integration_aws", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := ImportPlan{
				Provider: tc.provider, Version: tc.revision,
				Options:          ImportOptions{Resources: []string{tc.selected}},
				ImportedResource: map[string][]terraformutils.Resource{tc.imported: tc.resources},
			}
			data, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "plan.json")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err = LoadPlanfile(path)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("LoadPlanfile error = %v, want %q", err, tc.want)
			}
		})
	}
}
