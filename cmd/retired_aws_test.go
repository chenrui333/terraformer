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

func TestRetiredConnectBotFilter(t *testing.T) {
	plan := ImportPlan{Provider: "aws", Options: ImportOptions{
		Resources: []string{"connect"},
		Filter:    []string{"aws_connect_bot_association=private-id"},
	}}
	err := plan.checkSelectors()
	if err == nil || !strings.Contains(err.Error(), "aws_connect_bot_association") || !strings.Contains(err.Error(), "new output directory") || strings.Contains(err.Error(), "private-id") {
		t.Fatalf("missing safe Connect recovery guidance: %v", err)
	}
}

func TestVoiceAnalyticsRetirementDoesNotBlockSIPOrIAM(t *testing.T) {
	plan := ImportPlan{Provider: "aws", ImportedResource: map[string][]terraformutils.Resource{
		"iam":           {terraformutils.NewSimpleResource("role", "role", "aws_iam_role", "aws", nil)},
		"chimesdkvoice": {terraformutils.NewSimpleResource("rule", "rule", "aws_chimesdkvoice_sip_rule", "aws", nil)},
	}}
	if err := plan.checkSelectors(); err != nil {
		t.Fatal(err)
	}
	const retired = "aws_chimesdkvoice_voice_profile_domain"
	plan.ImportedResource["renamed"] = []terraformutils.Resource{terraformutils.NewSimpleResource("domain", "domain", retired, "aws", nil)}
	if err := plan.checkSelectors(); err == nil || !strings.Contains(err.Error(), retired) || !strings.Contains(err.Error(), "regenerate") {
		t.Fatalf("missing Voice Analytics recovery guidance: %v", err)
	}
}

func TestRetiredAWSPlanServices(t *testing.T) {
	for _, service := range []string{"appmesh", "lex", "lexv2models", "media_store", "opsworks", "pinpoint", "qldb", "waf", "waf_regional", "wafv2_regional", "pinpointsmsvoicev2"} {
		t.Run(service, func(t *testing.T) {
			for _, plan := range []*ImportPlan{
				{Provider: "aws", Options: ImportOptions{Resources: []string{"vpc", service}}},
				{Provider: "aws", ImportedResource: map[string][]terraformutils.Resource{service: {}}},
			} {
				// Legacy plans can lack results; the current exporter refuses those.
				path := filepath.Join(t.TempDir(), "plan.json")
				plan.Version = version.Version
				data, err := json.Marshal(plan)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
				_, err = LoadPlanfile(path)
				if service == "lexv2models" || service == "wafv2_regional" || service == "pinpointsmsvoicev2" {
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
