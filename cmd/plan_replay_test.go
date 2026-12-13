// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

func TestPlanRejectsIncompleteInventoryBeforePublication(t *testing.T) {
	for name, change := range map[string]func(*ImportPlan){
		"unselected service": func(p *ImportPlan) { p.ImportedResource["other"] = nil },
		"excluded service":   func(p *ImportPlan) { p.Options.Excludes = []string{"svc"} },
		"wildcard": func(p *ImportPlan) {
			p.Options.Resources = []string{"*"}
			p.ImportedResource = map[string][]terraformutils.Resource{"*": nil}
		},
		"missing configuration": func(p *ImportPlan) {
			p.Options.Output = "json"
			p.ImportedResource["svc"][0].Item = nil
		},
		"missing provider": func(p *ImportPlan) { p.ImportedResource["svc"][0].Provider = "" },
		"other publisher":  func(p *ImportPlan) { p.ImportedResource["svc"][0].Provider = "old/sample" },
		"invalid typed state": func(p *ImportPlan) {
			p.ImportedResource["svc"][0].InstanceState.TypedAttributes = json.RawMessage(`null`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			provider, plan, _ := replayFixture(t)
			change(plan)
			if err := ImportFromPlan(provider, plan); err == nil {
				t.Error("published an incomplete inventory")
			}
			if err := ExportPlanFile(plan, plan.Options.PathOutput, "plan.json"); err == nil {
				t.Error("saved an incomplete inventory")
			}
			entries, err := os.ReadDir(plan.Options.PathOutput)
			if err != nil || len(entries) != 0 {
				t.Fatalf("created output before rejecting plan: %v, %v", entries, err)
			}
		})
	}
}

func TestSavedPlanRejectsRetiredInventoryUnderEditedService(t *testing.T) {
	for _, tc := range []struct{ provider, service, resource string }{
		{"aws", "wafv2_regional", "aws_wafregional_web_acl"},
		{"aws", "wafv2_cloudfront", "aws_waf_rule"},
		{"aws", "pinpointsmsvoicev2", "aws_pinpoint_app"},
		{"aws", "s3", "aws_media_store_container"},
		{"aws", "s3", "aws_appmesh_mesh"},
		{"aws", "s3", "aws_opsworks_stack"},
		{"aws", "s3", "aws_qldb_ledger"},
		{"octopusdeploy", "projects", "octopusdeploy_certificate"},
		{"octopusdeploy", "projects", "octopusdeploy_account"},
		{"octopusdeploy", "projects", "octopusdeploy_feed"},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			plan := ImportPlan{
				Version: version.Version, Provider: tc.provider, ProviderSource: terraformutils.ProviderSource(tc.provider),
				Options: ImportOptions{Resources: []string{tc.service}},
				ImportedResource: map[string][]terraformutils.Resource{
					tc.service: {terraformutils.NewSimpleResource("id", "item", tc.resource, tc.provider, nil)},
				},
			}
			if _, err := LoadPlanfile(writeReplayPlan(t, plan)); err == nil || !strings.Contains(err.Error(), "regenerate") {
				t.Fatalf("expected migration guidance, got %v", err)
			}
		})
	}
}

func TestSavedPlanRejectsStaleTypedFilters(t *testing.T) {
	for _, tc := range []struct{ provider, selector, filter, want string }{
		{"datadog", "integration_aws_account", "Type=datadog_integration_aws;Name=id;Value=old", "integration_aws_account"},
		{"aws", "wafv2_regional", "wafregional_web_acl=old", `AWS shut down "waf_regional"`},
		{"fastly", "service_v1", "Type=service_v1;Name=id;Value=old", `obsolete Fastly resource "service_v1"`},
		{"fastly", "service_v1", "Type=fastly_service_v1;Name=id;Value=old", `obsolete Fastly resource "fastly_service_v1"`},
		{"fastly", "service_v1", "service_acl_entries_v1=old/acl", `obsolete Fastly resource "service_acl_entries_v1"`},
		{"octopusdeploy", "projects", "octopusdeploy_feed=old", `Octopus Deploy provider no longer supports "octopusdeploy_feed"`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			plan := ImportPlan{
				Version: version.Version, Provider: tc.provider, ProviderSource: terraformutils.ProviderSource(tc.provider),
				Options:          ImportOptions{Resources: []string{tc.selector}, Filter: []string{tc.filter}},
				ImportedResource: map[string][]terraformutils.Resource{tc.selector: nil},
			}
			_, err := LoadPlanfile(writeReplayPlan(t, plan))
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "regenerate") {
				t.Fatalf("expected migration guidance mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

func TestFastlyPlanPreservesServiceIDAlias(t *testing.T) {
	for _, tc := range []struct{ filter, typ string }{
		{"service_v1=svc", "fastly_service_vcl"},
		{"fastly_service_v1=other:svc", "fastly_service_compute"},
		{"Type=fastly_service_vcl;Name=id;Value=svc", "fastly_service_vcl"},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			dir := t.TempDir()
			row := terraformutils.NewResource("svc", "example", tc.typ, "fastly", map[string]string{"id": "svc"}, nil, nil)
			row.Item = map[string]any{"name": "example"}
			plan := &ImportPlan{
				Provider:         "fastly",
				Options:          ImportOptions{Resources: []string{"service_v1"}, Filter: []string{tc.filter}},
				ImportedResource: map[string][]terraformutils.Resource{"service_v1": {row}},
			}
			if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			saved, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
			if err != nil {
				t.Fatal(err)
			}
			rows := saved.ImportedResource["service_v1"]
			if len(rows) != 1 || rows[0].InstanceInfo.Type != tc.typ || len(saved.Options.Filter) != 1 || saved.Options.Filter[0] != tc.filter {
				t.Fatal("lost the original service ID selector or current resource type")
			}
		})
	}
}

func TestSavedPlanFilterDiagnosticOmitsFilterContents(t *testing.T) {
	plan := ImportPlan{
		Provider: "aws", Version: version.Version,
		Options: ImportOptions{Filter: []string{"instance=ok", "private-key='private-value"}},
	}
	_, err := LoadPlanfile(writeReplayPlan(t, plan))
	cause, ok := errors.AsType[*terraformutils.FilterParseError](err)
	if !ok || cause.Error() != "unbalanced single quote" || !strings.Contains(err.Error(), "filter at index 1") {
		t.Fatalf("expected filter index and syntax error, got %v", err)
	}
	if strings.Contains(err.Error(), "private-") {
		t.Fatal("filter diagnostic exposed input")
	}
}

func TestSavedPlanRejectsNullArgument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.json")
	data := `{"Version":"` + version.Version + `","Provider":"google","Args":["global","project",null]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPlanfile(path); err == nil {
		t.Fatal("null provider argument silently became an empty variant")
	}
}

func TestSavedPlanPreservesCurrentSiblings(t *testing.T) {
	for _, typ := range []string{"aws_wafv2_web_acl", "aws_pinpointsmsvoicev2_phone_number"} {
		plan := ImportPlan{
			Version: version.Version, Provider: "aws",
			Options:          ImportOptions{Resources: []string{"wafv2_regional", "pinpointsmsvoicev2"}, Filter: []string{typ + "=wanted"}},
			ImportedResource: map[string][]terraformutils.Resource{"active": {terraformutils.NewSimpleResource("id", "item", typ, "aws", nil)}},
		}
		if _, err := LoadPlanfile(writeReplayPlan(t, plan)); err != nil {
			t.Fatalf("rejected active resource %s: %v", typ, err)
		}
	}
}

func TestSavedPlanPreflightBeforeProviderInit(t *testing.T) {
	for name, mutate := range map[string]func(*ImportPlan){
		"unselected service": func(p *ImportPlan) { p.ImportedResource["other"] = nil },
		"missing resource":   func(p *ImportPlan) { p.ImportedResource["svc"][0].InstanceState = nil },
		"missing path":       func(p *ImportPlan) { p.Options.PathOutput = "" },
		"unknown format":     func(p *ImportPlan) { p.Options.Output = "yaml" },
		"missing region":     func(p *ImportPlan) { p.Args = nil },
		"other profile":      func(p *ImportPlan) { p.Options.Profile = "other" },
		"other region":       func(p *ImportPlan) { p.Options.Regions = []string{"other"} },
	} {
		t.Run(name, func(t *testing.T) {
			_, plan, _ := replayFixture(t)
			plan.Provider = "aws"
			plan.Args = []string{"us-east-1", ""}
			plan.ImportedResource["svc"][0].Provider = "aws"
			mutate(plan)
			p := &initializationTrackingProvider{}
			_, err := plan.initProvider(map[string]func() terraformutils.ProviderGenerator{
				"aws": func() terraformutils.ProviderGenerator { return p },
			})
			if err == nil || p.initCalled {
				t.Fatalf("invalid replay reached provider: init=%t, err=%v", p.initCalled, err)
			}
		})
	}
}

func TestReplayRejectsMismatchedProviderAndLegacyVersion(t *testing.T) {
	for _, tc := range []struct{ name, provider, source, revision string }{
		{"version", "sample", "", "0.13.20"},
		{"publisher", "sample", "old/sample", version.Version},
		{"missing publisher", "xenorchestra", "", version.Version},
		{"different adapter", "other", "", version.Version},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, plan, _ := replayFixture(t)
			plan.Provider, plan.ProviderSource, plan.Version = tc.provider, tc.source, tc.revision
			plan.ImportedResource["svc"][0].Provider = tc.provider
			if err := ImportFromPlan(provider, plan); err == nil {
				t.Error("replayed incompatible saved data with supplied provider")
			}
			if tc.name != "different adapter" {
				if err := ExportPlanFile(plan, plan.Options.PathOutput, "plan.json"); err == nil {
					t.Error("re-export silently relabeled an incompatible plan")
				}
			}
		})
	}
}

func TestReplayPreservesEmptyConfiguration(t *testing.T) {
	for _, format := range []string{"hcl", "json"} {
		t.Run(format, func(t *testing.T) {
			provider, plan, dir := replayFixture(t)
			plan.Options.Output = format
			plan.ImportedResource["svc"][0].Item = map[string]interface{}{}
			if err := ExportPlanFile(plan, plan.Options.PathOutput, "plan.json"); err != nil {
				t.Fatal(err)
			}
			loaded, err := LoadPlanfile(filepath.Join(plan.Options.PathOutput, "plan.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := ImportFromPlan(provider, loaded); err != nil {
				t.Fatal(err)
			}
			if format == "json" {
				var data struct {
					Resource map[string]map[string]map[string]any
				}
				if err := json.Unmarshal(savedFile(t, filepath.Join(dir, "record.tf.json")), &data); err != nil {
					t.Fatal(err)
				}
				if data.Resource["sample_record"]["tfer--one"] == nil {
					t.Fatal("configuration block was removed or became null")
				}
			} else if !strings.Contains(string(savedFile(t, filepath.Join(dir, "record.tf"))), `resource "sample_record" "tfer--one" {`) {
				t.Fatal("empty resource block was dropped")
			}
		})
	}
}

func TestReplayKeepsCanonicalProviderSource(t *testing.T) {
	provider, plan, dir := replayFixture(t)
	plan.ImportedResource["svc"][0].Provider = "hashicorp/sample"
	plan.ImportedResource["svc"][0].InstanceState.TypedAttributes = json.RawMessage(`{"id":"one","size":9007199254740993}`)
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	state := string(savedFile(t, filepath.Join(dir, "terraform.tfstate")))
	if !strings.Contains(state, "registry.terraform.io/hashicorp/sample") || !strings.Contains(state, "9007199254740993") {
		t.Fatal("lost the source address or exact numeric state")
	}
}

func writeReplayPlan(t *testing.T, plan ImportPlan) string {
	t.Helper()
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
