// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/schematest"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// An outcome of the current import must be understood completely.
func TestOutcomeContract(t *testing.T) {
	var known []string
	for _, reason := range importreport.Reasons() {
		known = append(known, string(reason))
	}
	if !slices.Equal(known, outcomeReasons) {
		t.Errorf("reasons %v, imports know %v", outcomeReasons, known)
	}
	read := func(report *importreport.Report, accept ...importreport.Reason) *review {
		path := filepath.Join(t.TempDir(), "outcome.json")
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := report.Outcome(importreport.Options{Command: importreport.CommandImport, Strict: len(accept) != 0, Accept: accept}).Write(f); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		r := &review{old: newSide("old"), new: newSide("new"), reasons: make(map[string][]string), versions: make(map[Version]bool)}
		if err := r.addOutcome(path); err != nil {
			t.Fatal(err)
		}
		return r
	}
	skipped := func(reason importreport.Reason, typ string) *importreport.Report {
		report := importreport.New()
		report.BeginScope("kubernetes", 0, importreport.Output{Kind: "configuration", State: "local"})
		report.RecognizeService("secrets").Add(importreport.Skip{Reason: reason, Type: typ, Objects: 1})
		return report
	}
	report := skipped(importreport.ReasonPermission, "heroku_app")
	r := read(report)
	if !slices.Equal(r.reasons["heroku_app"], []string{"permission"}) || r.new.gaps["incomplete-import"] != 1 || len(r.new.gaps) != 1 || len(r.versions) != 1 {
		t.Errorf("%v, %v, %v", r.reasons, r.new.gaps, r.versions)
	}
	// Only a finished import can have accepted skips.
	report = skipped(importreport.ReasonCredential, "kubernetes_secret_v1")
	if r := read(report, importreport.ReasonCredential); r.new.gaps["incomplete-import"] != 1 {
		t.Error("accepted an import that did not finish")
	}
	report.ServiceDiscovered("secrets", 0, 1)
	report.ScopePublished(report.CurrentScope(), map[string]int{"secrets": 1})
	if r := read(report); r.new.gaps["incomplete-import"] != 1 {
		t.Error("a skip that nobody accepted is not counted")
	}
	if r := read(report, importreport.ReasonCredential); len(r.new.gaps) != 0 || !slices.Equal(r.reasons["kubernetes_secret_v1"], []string{"credential"}) {
		t.Errorf("%v, %v", r.new.gaps, r.reasons)
	}
}

func TestEveryCodeIsExplained(t *testing.T) {
	doc, err := os.ReadFile("../../docs/upgrade-review.md")
	if err != nil {
		t.Fatal(err)
	}
	definitions := schematest.Read(t, "../../docs/schemas/upgrade-review-v1.schema.json").Root
	at := func(rule map[string]any, path ...string) map[string]any {
		for _, name := range path {
			rule = rule[name].(map[string]any)
		}
		return rule
	}
	for _, list := range []struct {
		codes map[string]meaning
		rule  map[string]any
	}{
		{codes, at(definitions, "$defs", "finding", "properties", "code")},
		{gapCodes, at(definitions, "properties", "incomplete_evidence", "items", "properties", "code")},
	} {
		var described []string
		for _, code := range list.rule["enum"].([]any) {
			described = append(described, code.(string))
		}
		slices.Sort(described)
		if names := slices.Sorted(maps.Keys(list.codes)); !slices.Equal(names, described) {
			t.Errorf("the schema has %v, the code %v", described, names)
		}
		for code, about := range list.codes {
			if !strings.Contains(string(doc), "`"+code+"`") {
				t.Errorf("docs/upgrade-review.md does not explain %s", code)
			}
			if text := strings.ToLower(about.text + about.action); strings.Contains(text, "safe") || about.text == "" || about.action == "" {
				t.Errorf("%s: %q", code, text)
			}
		}
	}
}

func TestPublicText(t *testing.T) {
	for text, want := range map[string]bool{
		"0.21.0": true, "~> 5.4.2": true, ">= 1.0, < 2.0": true, "dev": true, "1.2.3-rc1": true, "v0.22.0": true, "1.2.3-beta.1": true,
		"111111111111": false, "1.2.3-canary": false, "1.2.3 canary": false, "": false, "0123456789abcdef": false,
	} {
		if (publicVersion(text) != "") != want {
			t.Errorf("version %q", text)
		}
	}
	for typ, want := range map[string]bool{"aws_vpc": true, "heroku_app": true, "canary_app": false, "aws": false, "aws_VPC": false, "aws_vpc-canary": false, "": false} {
		if (publicType(typ) != "") != want {
			t.Errorf("type %q", typ)
		}
	}
}
