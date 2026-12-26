// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"
)

const sensitiveTestValue = "synthetic-credential"

func sensitiveTestSchema() *providerproto.GetProviderSchemaResponse {
	plain := func() *configschema.Attribute { return &configschema.Attribute{Type: cty.String, Optional: true} }
	secret := func() *configschema.Attribute {
		return &configschema.Attribute{Type: cty.String, Optional: true, Sensitive: true}
	}
	login := configschema.Block{Attributes: map[string]*configschema.Attribute{"user": plain(), "password": secret()}}
	object := func(nesting configschema.NestingMode) *configschema.Attribute {
		return &configschema.Attribute{Optional: true, NestedType: &configschema.Object{
			Nesting: nesting, Attributes: map[string]*configschema.Attribute{"token": secret()},
		}}
	}
	return &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{
		"demo_plain": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": plain(), "name": plain()}}},
		"demo_key": {Block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id": plain(), "key": secret(), "fingerprint": {Type: cty.String, Computed: true, Sensitive: true},
		}}},
		"demo_nested": {Block: &configschema.Block{
			Attributes: map[string]*configschema.Attribute{
				"id": plain(), "single": object(configschema.NestingSingle), "by_name": object(configschema.NestingMap),
			},
			BlockTypes: map[string]*configschema.NestedBlock{
				"login":  {Block: login, Nesting: configschema.NestingList},
				"member": {Block: login, Nesting: configschema.NestingSet},
				"label":  {Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"name": plain()}}, Nesting: configschema.NestingSet},
			},
		}},
	}}
}

func sensitiveTestResource(kind, name, attributes string) Resource {
	r := NewSimpleResource(name, name, kind, "demo", nil)
	r.InstanceState.TypedAttributes = json.RawMessage(attributes)
	return r
}

func markedPaths(t *testing.T, r Resource) string {
	t.Helper()
	review := newSensitiveReview(sensitiveTestSchema())
	if err := review.markState(&r); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	data, err := json.Marshal(r.InstanceState.SensitivePaths)
	if err == nil {
		err = json.Compact(&out, data)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// These are the paths that Terraform 1.17 and OpenTofu 1.11 store themselves.
func TestStateMarksSchemaSensitiveValues(t *testing.T) {
	attr := func(name string) string { return `{"type":"get_attr","value":"` + name + `"}` }
	index := func(key, typ string) string {
		return `{"type":"index","value":{"value":` + key + `,"type":"` + typ + `"}}`
	}
	path := func(steps ...string) string { return "[" + strings.Join(steps, ",") + "]" }
	for _, tc := range []struct {
		name, kind, attributes string
		want                   []string
	}{
		{"nothing sensitive", "demo_plain", `{"id":"1","name":"a"}`, nil},
		{"null and computed values", "demo_key", `{"id":"1","key":null,"fingerprint":"f"}`,
			[]string{path(attr("fingerprint")), path(attr("key"))}},
		{"empty blocks", "demo_nested", `{"id":"1","single":null,"by_name":{},"login":[],"member":[],"label":[{"name":"a"}]}`, nil},
		{"nested values", "demo_nested", `{"id":"1","single":{"token":"a"},"by_name":{"b.c":{"token":"b"},"a\"":{"token":"a"}},
			"login":[{"user":"a","password":"p"},{"user":"b","password":null}],"member":[{"user":"a","password":"` + sensitiveTestValue + `"}]}`,
			[]string{
				path(attr("by_name"), index(`"a\""`, "string"), attr("token")),
				path(attr("by_name"), index(`"b.c"`, "string"), attr("token")),
				path(attr("login"), index("0", "number"), attr("password")),
				path(attr("login"), index("1", "number"), attr("password")),
				path(attr("member")),
				path(attr("single"), attr("token")),
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := "null"
			if tc.want != nil {
				want = "[" + strings.Join(tc.want, ",") + "]"
			}
			if got := markedPaths(t, sensitiveTestResource(tc.kind, "one", tc.attributes)); got != want {
				t.Fatalf("got  %s\nwant %s", got, want)
			}
		})
	}
}

// A saved plan is replayed without a schema, and must publish the same state.
func TestReplayKeepsSensitiveMarksAndNothingElseChanges(t *testing.T) {
	rows := []Resource{
		sensitiveTestResource("demo_key", "key", `{"id":"1","key":"`+sensitiveTestValue+`","fingerprint":"<f>"}`),
		sensitiveTestResource("demo_nested", "nested", `{"id":"2","login":[{"user":"a","password":"p"}]}`),
		sensitiveTestResource("demo_plain", "plain", `{"id":"3","name":"a"}`),
	}
	before, err := PrintTfState(rows)
	if err != nil {
		t.Fatal(err)
	}
	review := newSensitiveReview(sensitiveTestSchema())
	for i := range rows {
		if err := review.markState(&rows[i]); err != nil {
			t.Fatal(err)
		}
	}
	direct, err := PrintTfState(rows)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	var replayed []Resource
	if err := json.Unmarshal(saved, &replayed); err != nil {
		t.Fatal(err)
	}
	var streamed bytes.Buffer
	if err := WriteTfState(t.Context(), &streamed, replayed); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(streamed.Bytes(), direct) {
		t.Fatal("replaying the saved plan changes the published state")
	}

	clearMarks := func(data []byte) string {
		var state TfStateV4
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		for _, r := range state.Resources {
			marked := len(*r.Instances[0].SensitiveAttributes) != 0
			if !bytes.Equal(data, before) && marked == (r.Type == "demo_plain") {
				t.Errorf("%s: marked = %t", r.Type, marked)
			}
			*r.Instances[0].SensitiveAttributes = nil
		}
		out, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if clearMarks(direct) != clearMarks(before) {
		t.Fatal("marking changed something else in state")
	}
}

func TestMarkingSkipsResourcesWithoutSensitiveFields(t *testing.T) {
	rows := make([]Resource, 1000)
	for i := range rows {
		rows[i] = sensitiveTestResource("demo_plain", "plain", `{"id":"1","name":"a"}`)
	}
	review := newSensitiveReview(sensitiveTestSchema())
	allocs := testing.AllocsPerRun(10, func() {
		for i := range rows {
			if review.markState(&rows[i]) != nil {
				t.Fatal("cannot mark state")
			}
		}
	})
	if allocs != 0 {
		t.Fatalf("%v allocations for 1000 resources with nothing to mark", allocs)
	}
}

func TestMarkSensitiveStateReportsUnreadableState(t *testing.T) {
	p := NewProvidersMapping(nil)
	p.AddService("nested", &Service{Resources: []Resource{sensitiveTestResource("demo_nested", "bad", `{"login":"`+sensitiveTestValue+`"}`)}})
	report := importreport.New()
	p.markSensitiveState(sensitiveTestSchema(), report)
	if !report.HasFailures() || strings.Contains(report.Events[0].Error, sensitiveTestValue) || report.Events[0].ResourceID != "demo_nested.tfer--bad" {
		t.Fatalf("wanted a redacted failure for the resource, got %+v", report.Events)
	}
}
