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

func TestReplaySource(t *testing.T) {
	for _, tc := range []struct {
		provider, source, selector, resource, suffix, want string
	}{
		{"xenorchestra", "terra-farm/xenorchestra", "", "", "", "vatesfr/xenorchestra"},
		{"xenorchestra", "", "", "", "", "regenerate"},
		{"xenorchestra", "Vatesfr/xenorchestra", "", "", "", ""},
		{"octopusdeploy", "", "environments", "", "", "regenerate"},
		{"octopusdeploy", "", "feeds", "", "", "feeds"},
		{"octopusdeploy", "", "", "certificates", "", "certificates"},
		{"octopusdeploy", "", "accounts", "", "", "accounts"},
		{"fastly", "", "service_v1", "fastly_service_v1", "", "obsolete"},
		{"fastly", "", "service_v1", "fastly_service_vcl", "", ""},
		{"aws", "", "vpc", "", "{}", "unexpected content"},
		{"aws", "", "vpc", "", "{", "unexpected content"},
		{"aws", "", "vpc", "", "\n", ""},
	} {
		plan := ImportPlan{Provider: tc.provider, ProviderSource: tc.source, Version: version.Version}
		plan.Options.Resources = []string{tc.selector}
		if tc.resource != "" {
			plan.ImportedResource = map[string][]terraformutils.Resource{tc.resource: {terraformutils.NewSimpleResource("id", "item", tc.resource, tc.provider, nil)}}
		}
		data, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "plan.json")
		if err := os.WriteFile(path, append(data, tc.suffix...), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = LoadPlanfile(path)
		if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
