// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"fmt"
	"testing"

	"github.com/chenrui333/terraformer/internal/upgrade"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// The review must read every file that an import publishes, in both syntaxes.
func TestUpgradeReviewReadsPublishedOutput(t *testing.T) {
	publish := func(format string, names map[string]string, shared string) string {
		var rows []terraformutils.Resource
		for id, name := range names {
			r := terraformutils.Resource{ResourceName: name, Provider: "heroku",
				Item:          map[string]any{"name": "it's ${not} a \"template\"", "text": "<<EOT\n{\n}\n\"a\": \"${b}\"\nEOT", "list": []any{map[string]any{"a": "b"}}, "map": map[string]any{"a": "c"}},
				InstanceInfo:  &tfcompat.InstanceInfo{Type: "heroku_app", Id: "heroku_app." + name},
				InstanceState: &tfcompat.InstanceState{ID: id, Attributes: map[string]string{"id": id}}}
			if shared != "" {
				r.SharedName = shared
			}
			rows = append(rows, r)
		}
		terraformutils.EscapeResourceLiterals(rows)
		dir := t.TempDir()
		if err := Publish(t.Context(), []Generation{{Path: dir, Owner: "scope", Counts: map[string]int{"items": len(rows)},
			RenderResources: func(stage string) ([]terraformutils.Resource, error) {
				return rows, StageHclFiles(rows, &testProvider{name: "heroku"}, stage, "items", false, format, true)
			}}}, nil); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for _, format := range []string{"hcl", "json"} {
		review := func(old, next string) string {
			r, err := upgrade.Run(t.Context(), upgrade.Input{Old: []string{old}, New: []string{next}})
			if err != nil {
				t.Fatal(err)
			}
			s := fmt.Sprint(r.Result, " ", r.Old.Resources, " ", r.New.Resources)
			for _, g := range r.Evidence {
				s += " " + g.Side + ":" + g.Code
			}
			for _, f := range r.Inferred.Findings {
				s += fmt.Sprint(" ", f.Code, "/", f.Rule, "/", f.Resources)
			}
			return s
		}
		first := publish(format, map[string]string{"1": "web", "2": "api"}, "")
		if got := review(first, publish(format, map[string]string{"1": "web", "2": "api"}, "")); got != "no_findings 2 2" {
			t.Errorf("%s: %s", format, got)
		}
		if got := review(first, publish(format, map[string]string{"1": "web_1", "3": "web_3"}, "web")); got != "findings 2 2 omitted/unknown/1 changed-address/shared-name/1 new-object//1" {
			t.Errorf("%s: %s", format, got)
		}
	}
}
