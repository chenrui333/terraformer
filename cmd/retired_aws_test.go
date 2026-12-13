// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestRetiredAWSPlanServices(t *testing.T) {
	for _, service := range []string{"appmesh", "media_store", "opsworks", "pinpoint", "qldb", "waf", "waf_regional", "wafv2_regional", "pinpointsmsvoicev2"} {
		t.Run(service, func(t *testing.T) {
			for _, plan := range []*ImportPlan{
				{Provider: "aws", Options: ImportOptions{Resources: []string{"vpc", service}}},
				{Provider: "aws", ImportedResource: map[string][]terraformutils.Resource{service: {}}},
			} {
				dir := t.TempDir()
				if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
					t.Fatal(err)
				}
				_, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
				if service == "wafv2_regional" || service == "pinpointsmsvoicev2" {
					if err != nil {
						t.Fatal(err)
					}
				} else if err == nil || !strings.Contains(err.Error(), service) || !strings.Contains(err.Error(), "regenerate") {
					t.Fatalf("missing recovery guidance: %v", err)
				}
			}
		})
	}
}
