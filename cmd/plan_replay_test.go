// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/version"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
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
		{"aws", "lexv2models", "aws_lex_bot"},
		{"aws", "connect", "aws_connect_bot_association"},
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

func TestReplayInventoryWireFormat(t *testing.T) {
	header := `,"provider":"aws","Version":"` + version.Version + `"}`
	row := `{"Item":{"large":9007199254740993}}`
	data := `{"importedresource":{"first":null,"second":[],"third":[{},` + row + `]},` +
		`"ImportedResource":{"fourth":[{}],"fourth":[]}` + header
	plan, err := decodePlan(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	first, ok := plan.ImportedResource["first"]
	if !ok || first != nil || plan.ImportedResource["second"] == nil || len(plan.ImportedResource["third"]) != 2 {
		t.Fatal("lost null, empty or populated service when merging inventory")
	}
	if got := plan.ImportedResource["fourth"]; got == nil || len(got) != 0 {
		t.Fatal("duplicate service did not replace the previous array")
	}
	if got := plan.ImportedResource["third"][1].Item["large"]; got != json.Number("9007199254740993") {
		t.Fatalf("resource number lost precision: %v", got)
	}

	for _, invalid := range []string{
		`"ImportedResource":[]`,
		`"ImportedResource":{"svc":{}}`,
		`"ImportedResource":{"svc":[{},{"Unknown":true}]}`,
		`"ImportedResource":{"svc":[{},]}`,
		`"ImportedResource":{"svc":[{}},`,
		`"ImportedResource":{"svc":[],}`,
		`"Options":{"Unknown":true}`,
		`"Unknown":true`,
	} {
		if _, err := decodePlan(strings.NewReader("{" + invalid + header)); err == nil {
			t.Errorf("accepted invalid plan field %s", invalid)
		}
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
			_, err := initSavedPlan(plan, map[string]func() terraformutils.ProviderGenerator{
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

func TestReplayRequiresDecodedVersion(t *testing.T) {
	provider, plan, dir := replayFixture(t)
	for _, data := range []string{`{"Provider":"sample"}`, `{"Provider":"sample","Version":""}`} {
		var decoded ImportPlan
		if err := json.Unmarshal([]byte(data), &decoded); err == nil || !strings.Contains(err.Error(), "version") {
			t.Fatalf("decoded a versionless saved plan: %v", err)
		}
	}
	plan.Version = version.Version
	path := writeReplayPlan(t, *plan)
	loaded, err := LoadPlanfile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ImportPlan
	if err := json.Unmarshal(savedFile(t, path), &decoded); err != nil {
		t.Fatal(err)
	}
	for _, saved := range []*ImportPlan{loaded, &decoded} {
		saved.Version = ""
		if err := ImportFromPlan(provider, saved); err == nil || !strings.Contains(err.Error(), "version") {
			t.Errorf("clearing the version bypassed replay validation: %v", err)
		}
		if err := ExportPlanFile(saved, dir, "plan.json"); err == nil || !strings.Contains(err.Error(), "version") {
			t.Errorf("re-export stamped a versionless saved plan: %v", err)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("versionless replay touched output: %v", err)
	}
}

func TestReplayProtectsProviderMetadata(t *testing.T) {
	for _, kind := range []string{"private", "identity", "ordinary attributes"} {
		t.Run(kind, func(t *testing.T) {
			provider, plan, dir := replayFixture(t)
			plan.Options.Resources = []string{"first", "svc"}
			plan.ImportedResource["first"] = []terraformutils.Resource{replayResource("2", "two", "sample_other")}
			state := plan.ImportedResource["svc"][0].InstanceState
			switch kind {
			case "private":
				state.Private = []byte("opaque")
			case "identity":
				state.Identity = &tfcompat.ResourceIdentity{Data: ctyjson.SimpleJSONValue{Value: cty.ObjectVal(map[string]cty.Value{
					"id": cty.StringVal("one"),
				})}}
			default:
				state.TypedAttributes = json.RawMessage(`{"private":true,"identity":"ordinary"}`)
			}
			if err := ImportFromPlan(provider, plan); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "terraform.tfstate")
			first := filepath.Join(plan.Options.PathOutput, "sample", "first", "terraform.tfstate")
			before, other := savedFile(t, path), savedFile(t, first)
			plan.ImportedResource["first"][0] = replayResource("3", "three", "sample_other")
			plan.ImportedResource["svc"][0].InstanceState.TypedAttributes = json.RawMessage(`{"id":"1","size":5}`)
			if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			saved, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
			if err != nil {
				t.Fatal(err)
			}
			err = ImportFromPlan(provider, saved)
			if kind == "ordinary attributes" {
				if err != nil || bytes.Equal(before, savedFile(t, path)) {
					t.Fatalf("ordinary resource attributes blocked replay: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "direct import") {
				t.Errorf("expected guidance before losing %s, got %v", kind, err)
			}
			if !bytes.Equal(before, savedFile(t, path)) || !bytes.Equal(other, savedFile(t, first)) {
				t.Error("replay changed a member of the protected batch")
			}
		})
	}
}

func TestReplayProviderRules(t *testing.T) {
	for _, tc := range []struct {
		name, provider, service, typ, want string
	}{
		{"overlapping services", "github", "members", "github_membership", "organization already includes members"},
		{"regrouped memberships", "github", "members", "github_membership", "github_membership cannot be imported under"},
		{"regrouped blocks", "github", "organization_blocks", "github_organization_block", "github_organization_block cannot be imported under"},
		{"regrouped projects", "github", "organization", "github_organization_project", "GitHub removed Projects (classic)"},
		{"old board reader", "honeycombio", "board", "honeycombio_flexible_board", "0.44.0"},
		{"regrouped board", "honeycombio", "trigger", "honeycombio_flexible_board", "0.44.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			create := providerGenerators()[tc.provider]
			if create == nil {
				t.Skip("provider not selected in this build")
			}
			t.Chdir(t.TempDir())
			_, plan, _ := replayFixture(t)
			plan.Version, plan.Provider = version.Version, tc.provider
			row := replayResource("1", "one", tc.typ)
			row.Provider = tc.provider
			plan.Options.Resources = []string{tc.service}
			plan.ImportedResource = map[string][]terraformutils.Resource{tc.service: {row}}
			if tc.provider == "github" {
				t.Setenv("GITHUB_APP_ID", "invalid-before-init")
				plan.Args = []string{"org", "", ""}
				aggregate := "organization"
				if strings.HasPrefix(tc.name, "regrouped") {
					aggregate = "repositories"
				}
				plan.Options.Resources = append(plan.Options.Resources, aggregate)
				plan.ImportedResource[aggregate] = []terraformutils.Resource{row}
			} else {
				t.Setenv("HONEYCOMB_API_KEY", "")
				dir := t.TempDir()
				t.Setenv("TF_DATA_DIR", dir)
				plugin := filepath.Join(dir, "providers", "registry.terraform.io", "honeycombio", "honeycombio", "0.43.0", runtime.GOOS+"_"+runtime.GOARCH)
				if err := os.MkdirAll(plugin, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(plugin, "terraform-provider-honeycombio_v0.43.0"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			root := NewCmdRoot()
			root.SetArgs([]string{"import", "plan", writeReplayPlan(t, *plan)})
			if err := root.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected CLI replay rejection before initialization, got %v", err)
			}
			if err := ImportFromPlan(create(), plan); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected Go replay rejection, got %v", err)
			}
		})
	}
}

// initSavedPlan starts the provider of a plan like terraformer import plan.
func initSavedPlan(plan *ImportPlan, factories map[string]func() terraformutils.ProviderGenerator) (terraformutils.ProviderGenerator, error) {
	provider, err := plan.selectProvider(factories)
	if err != nil {
		return nil, err
	}
	return provider, initSavedProvider(provider, plan.Args)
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

// The conversion writes defaults of one provider version, so the output must
// not select another one.
func TestReplayKeepsProviderVersion(t *testing.T) {
	for name, tc := range map[string]struct{ converted, installed, want, fails string }{
		"no plugin":           {converted: "1.2.3", want: `"~> 1.2.3"`},
		"later patch":         {converted: "1.2.3", installed: "1.2.4", want: `"~> 1.2.3"`},
		"earlier patch":       {converted: "1.2.3", installed: "1.2.2", fails: "1.2.2 is selected"},
		"other minor version": {converted: "1.2.3", installed: "1.3.3", fails: "1.3.3 is selected"},
		"old plan":            {installed: "1.3.3", want: `"~> 1.3.3"`},
		"edited version":      {converted: `1.2.3" x`, fails: "invalid provider version"},
	} {
		t.Run(name, func(t *testing.T) {
			provider, plan, dir := replayFixture(t)
			t.Chdir(t.TempDir())
			t.Setenv("HOME", t.TempDir())
			t.Setenv("TF_DATA_DIR", ".terraform")
			if tc.installed != "" {
				folder := filepath.Join(".terraform", "providers", "registry.terraform.io", "hashicorp", "sample", tc.installed, runtime.GOOS+"_"+runtime.GOARCH)
				if err := os.MkdirAll(folder, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(folder, "terraform-provider-sample_v"+tc.installed), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			plan.Version, plan.ProviderVersion = version.Version, tc.converted
			loaded, err := LoadPlanfile(writeReplayPlan(t, *plan))
			if err == nil {
				err = ImportFromPlan(provider, loaded)
			}
			if tc.fails != "" {
				if err == nil || !strings.Contains(err.Error(), tc.fails) {
					t.Errorf("error = %v, want %q", err, tc.fails)
				}
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Errorf("a refused replay touched the output: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// Terraform reads this escape as ">".
			if got := strings.ReplaceAll(string(savedFile(t, filepath.Join(dir, "provider.tf"))), `\u003e`, ">"); !strings.Contains(got, tc.want) {
				t.Errorf("provider.tf has no %s:\n%s", tc.want, got)
			}
		})
	}
}

// Only a plan from an older build has no version. An edited one must not look
// like that.
func TestReplayRefusesClearedProviderVersion(t *testing.T) {
	_, plan, _ := replayFixture(t)
	plan.Version, plan.ProviderVersion = version.Version, "1.2.3"
	saved := string(savedFile(t, writeReplayPlan(t, *plan)))
	field := regexp.MustCompile(`"ProviderVersion": ?"1\.2\.3"`)
	if !field.MatchString(saved) {
		t.Fatal("the plan has no provider version")
	}
	for _, edited := range []string{
		`"ProviderVersion":null`, `"ProviderVersion":""`, `"ProviderVersion":123`, `"ProviderVersion":"1.2"`,
		`"ProviderVersion":"1.2.3-rc..1"`, `"ProviderVersion":"1.2.3-."`, `"ProviderVersion":"1.2.3-"`, `"ProviderVersion":"1.2.3rc1"`, `"ProviderVersion":"1.2.3-rc~1"`,
		`"ProviderVersion":"01.2.3"`, `"ProviderVersion":"v1.2.3"`, `"ProviderVersion":"1.2.3.4"`, `"ProviderVersion":"1.2.3+x"`,
		`"ProviderVersion":"1.2.99999999999999999999"`, `"ProviderVersion":" 1.2.3"`,
		`"ProviderVersion":"1.2.3","ProviderVersion":"1.2.3"`, `"ProviderVersion":"1.2.3","providerversion":null`,
	} {
		var decoded ImportPlan
		if err := json.Unmarshal([]byte(field.ReplaceAllLiteralString(saved, edited)), &decoded); !errors.Is(err, errProviderVersion) {
			t.Errorf("%s: error = %v", edited, err)
		}
	}
	var decoded ImportPlan
	if err := json.Unmarshal([]byte(field.ReplaceAllLiteralString(saved, `"ProviderVersion":"1.2.3-rc.1"`)), &decoded); err != nil || decoded.ProviderVersion != "1.2.3-rc.1" {
		t.Errorf("prerelease: %q, %v", decoded.ProviderVersion, err)
	}
}
