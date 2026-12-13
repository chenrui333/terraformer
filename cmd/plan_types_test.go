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

func TestRetiredPlanTypes(t *testing.T) {
	for _, tc := range []struct{ provider, service, legacy, current string }{
		{"logzio", "alerts", "logzio_alert", "logzio_alert_v2"},
		{"honeycombio", "board", "honeycombio_board", "honeycombio_flexible_board"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "plan.json")
			load := func(revision, kind string) error {
				row := terraformutils.NewSimpleResource("123", "example", kind, tc.provider, nil)
				data, err := json.Marshal(ImportPlan{
					Provider: tc.provider, Version: revision, ProviderSource: terraformutils.ProviderSource(tc.provider),
					Options:          ImportOptions{Resources: []string{tc.service}, Filter: []string{tc.legacy + "=123"}},
					ImportedResource: map[string][]terraformutils.Resource{tc.service: {row}},
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
				_, err = LoadPlanfile(path)
				return err
			}
			for _, revision := range []string{"0.13.20", version.Version} {
				if err := load(revision, tc.legacy); err == nil || !strings.Contains(err.Error(), tc.current) {
					t.Errorf("%s: expected migration to %s, got %v", revision, tc.current, err)
				}
			}
			invalid := ImportPlan{Provider: tc.provider, Options: ImportOptions{Filter: []string{"private-key='private-value"}}}
			if err := invalid.checkSelectors(); err == nil || strings.Contains(err.Error(), "private-value") {
				t.Fatalf("malformed filter not rejected safely: %v", err)
			}
			if err := load(version.Version, tc.current); err != nil {
				t.Fatalf("current row with compatible filter: %v", err)
			}
		})
	}
}
