// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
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
	loose := configschema.Block{Attributes: map[string]*configschema.Attribute{"any": {Type: cty.DynamicPseudoType, Optional: true}, "password": secret()}}
	rule := configschema.Block{Attributes: loose.Attributes, BlockTypes: map[string]*configschema.NestedBlock{
		"inner": {Block: loose, Nesting: configschema.NestingList}, "by_key": {Block: loose, Nesting: configschema.NestingMap},
		"one": {Block: loose, Nesting: configschema.NestingSingle}, "login": {Block: login, Nesting: configschema.NestingMap},
		"member": {Block: login, Nesting: configschema.NestingSet},
	}}
	return &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{
		"demo_dynamic": {Block: &configschema.Block{
			Attributes: map[string]*configschema.Attribute{"id": plain(), "hidden": {Type: cty.DynamicPseudoType, Optional: true, Sensitive: true}},
			BlockTypes: map[string]*configschema.NestedBlock{
				"rule": {Block: rule, Nesting: configschema.NestingList}, "group": {Block: rule, Nesting: configschema.NestingMap}, "by_key": {Block: loose, Nesting: configschema.NestingMap},
				"member": {Block: loose, Nesting: configschema.NestingSet}, "one": {Block: loose, Nesting: configschema.NestingSingle},
			},
		}},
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
		{"absent dynamic blocks", "demo_dynamic", `{"id":"1","hidden":null,"rule":null,"by_key":{"value":{},"type":["object",{}]},"member":[],"one":null}`,
			[]string{path(attr("hidden"))}},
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

// The value of dynamic blocks has a type of its own, which decides the steps.
// Decode the state as Terraform does and look for secrets outside every path.
func TestSensitivePathsMatchDynamicValues(t *testing.T) {
	const kind = "demo_dynamic"
	schema := sensitiveTestSchema()
	text := cty.StringVal
	loose := func(v cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{"any": v, "password": text(sensitiveTestValue)})
	}
	login := cty.ObjectVal(map[string]cty.Value{"user": text("a"), "password": text(sensitiveTestValue)})
	byKey := cty.ObjectVal(map[string]cty.Value{`a.b"`: loose(cty.True), "c": loose(text("x"))})
	rule := func(inner cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{
			"any": text("x"), "password": text(sensitiveTestValue), "inner": inner, "by_key": byKey, "one": loose(cty.True),
			"login": cty.MapVal(map[string]cty.Value{"d.e": login}), "member": cty.SetVal([]cty.Value{login}),
		})
	}
	for name, fields := range map[string]map[string]cty.Value{
		"list in list": {"rule": cty.TupleVal([]cty.Value{rule(cty.TupleVal([]cty.Value{loose(cty.True), loose(text("x"))})), rule(cty.NullVal(cty.DynamicPseudoType))})},
		"list in map":  {"group": cty.ObjectVal(map[string]cty.Value{"g": rule(cty.TupleVal([]cty.Value{loose(cty.True)}))})},
		"outer map":    {"by_key": byKey},
		"not a list":   {"one": loose(cty.True), "member": cty.SetVal([]cty.Value{loose(cty.True)})},
	} {
		t.Run(name, func(t *testing.T) {
			typ := schema.ResourceTypes[kind].Block.ImpliedType().WithoutOptionalAttributesDeep()
			values := map[string]cty.Value{}
			for field, typ := range typ.AttributeTypes() {
				values[field] = cty.NullVal(typ)
			}
			maps.Copy(values, fields)
			r := NewSimpleResource("one", "one", kind, "demo", nil)
			raw, err := tfcompat.MarshalTypedAttributesFromValue(cty.ObjectVal(values), typ)
			if err != nil {
				t.Fatal(err)
			}
			r.InstanceState.TypedAttributes = raw
			if err := newSensitiveReview(schema).markState(&r); err != nil {
				t.Fatal(err)
			}
			state, err := ctyjson.Unmarshal(raw, typ)
			if err != nil {
				t.Fatal(err)
			}
			var paths []cty.Path
			for _, encoded := range r.InstanceState.SensitivePaths {
				path := decodeStatePath(t, encoded)
				if _, err := path.Apply(state); err != nil {
					t.Errorf("%s does not exist in the state: %v", encoded, err)
				}
				paths = append(paths, path)
			}
			secrets := 0
			if err := cty.Walk(state, func(path cty.Path, value cty.Value) (bool, error) {
				if value.Type() == cty.String && value.RawEquals(text(sensitiveTestValue)) {
					secrets++
					if !slices.ContainsFunc(paths, path.HasPrefix) {
						t.Errorf("no path covers the secret at %#v", path)
					}
				}
				return true, nil
			}); err != nil || secrets == 0 {
				t.Fatalf("found %d secrets: %v", secrets, err)
			}
		})
	}
}

func decodeStatePath(t *testing.T, raw json.RawMessage) cty.Path {
	t.Helper()
	var steps []struct {
		Type  string
		Value json.RawMessage
	}
	if err := json.Unmarshal(raw, &steps); err != nil {
		t.Fatal(err)
	}
	var path cty.Path
	for _, step := range steps {
		if step.Type == "get_attr" {
			var name string
			if err := json.Unmarshal(step.Value, &name); err != nil {
				t.Fatal(err)
			}
			path = path.GetAttr(name)
			continue
		}
		key, err := ctyjson.Unmarshal(step.Value, cty.DynamicPseudoType)
		if err != nil {
			t.Fatal(err)
		}
		path = path.Index(key)
	}
	return path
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

func TestReviewIsFreeWithoutSensitiveValues(t *testing.T) {
	for _, kind := range []string{"demo_plain", "demo_key"} { // the second has a sensitive argument without a value
		rows := make([]Resource, 1000)
		for i := range rows {
			rows[i] = sensitiveTestResource(kind, "plain", `{"id":"1","name":"a"}`)
			rows[i].Item = map[string]any{"id": "1", "name": "a", "key": ""}
		}
		review := newSensitiveReview(sensitiveTestSchema())
		allocs := testing.AllocsPerRun(10, func() {
			for i := range rows {
				if review.markState(&rows[i]) != nil {
					t.Fatal("cannot mark state")
				}
				review.warn(&rows[i])
			}
		})
		if allocs != 0 {
			t.Fatalf("%s: %v allocations for 1000 resources with nothing to report", kind, allocs)
		}
	}
}

func TestSensitiveReviewReportsUnreadableState(t *testing.T) {
	p := NewProvidersMapping(nil)
	p.AddService("nested", &Service{Resources: []Resource{sensitiveTestResource("demo_nested", "bad", `{"login":"`+sensitiveTestValue+`"}`)}})
	report := importreport.New()
	p.reviewSensitiveValues(sensitiveTestSchema(), report)
	if !report.HasFailures() || strings.Contains(report.Events[0].Error, sensitiveTestValue) || report.Events[0].ResourceID != "demo_nested.tfer--bad" {
		t.Fatalf("wanted a redacted failure for the resource, got %+v", report.Events)
	}
}

func reviewLog(t *testing.T, schema *providerproto.GetProviderSchemaResponse, rows ...Resource) string {
	t.Helper()
	var out bytes.Buffer
	defer func(w io.Writer, flags int) { log.SetOutput(w); log.SetFlags(flags) }(log.Writer(), log.Flags())
	log.SetOutput(&out)
	log.SetFlags(0)
	p := NewProvidersMapping(nil)
	p.AddService("demo", &Service{Resources: rows})
	p.reviewSensitiveValues(schema, importreport.New())
	return out.String()
}

func TestSensitiveArgumentsAreReportedWithoutTheirValue(t *testing.T) {
	with := func(kind string, item map[string]any) Resource {
		r := sensitiveTestResource(kind, "one", `{"id":"1"}`)
		r.Item = item
		return r
	}
	for _, tc := range []struct {
		name string
		row  Resource
		want string // field paths, or nothing if there must be no warning
	}{
		{"argument", with("demo_key", map[string]any{"key": sensitiveTestValue}), "key"},
		{"empty", with("demo_key", map[string]any{"key": ""}), ""},
		{"null", with("demo_key", map[string]any{"key": nil}), ""},
		{"reference", with("demo_key", map[string]any{"key": "${demo_password.one.result}"}), ""},
		{"not a reference", with("demo_key", map[string]any{"key": "$${" + sensitiveTestValue + "}"}), "key"},
		{"template around a reference", with("demo_key", map[string]any{"key": "${demo.one.id}-" + sensitiveTestValue}), "key"},
		{"nested", with("demo_nested", map[string]any{
			"single":  map[string]any{"token": sensitiveTestValue},
			"by_name": map[string]any{sensitiveTestValue: map[string]any{"token": sensitiveTestValue}},
			"login":   []any{map[string]any{"user": "a"}, map[string]any{"password": sensitiveTestValue}},
			"member":  []map[string]any{{"user": sensitiveTestValue}},
		}), "by_name.*.token, login.password, single.token"},
		{"not marked by the provider", with("kubernetes_secret_v1_data", map[string]any{"data": map[string]any{"KEY": sensitiveTestValue}}), "data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := sensitiveTestSchema()
			schema.ResourceTypes["kubernetes_secret_v1_data"] = configschema.Schema{Block: &configschema.Block{}}
			want := ""
			if tc.want != "" {
				want = "[WARN] " + tc.row.InstanceInfo.Type + ".tfer--one: the generated configuration contains sensitive values: " + tc.want + "\n"
			}
			if got := reviewLog(t, schema, tc.row); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

func TestSensitiveStateIsReportedWithoutItsValue(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		item       map[string]any
		attributes map[string]string
		want       string
	}{
		{"computed", "demo_key", nil, map[string]string{"fingerprint": sensitiveTestValue}, "fingerprint"},
		{"argument that is only in state", "demo_key", nil, map[string]string{"key": sensitiveTestValue}, "key"},
		{"empty", "demo_key", nil, map[string]string{"fingerprint": ""}, ""},
		{"nested", "demo_nested", nil, map[string]string{
			"login.#": "1", "login.0.user": "a", "login.0.password": sensitiveTestValue,
			"by_name.%": "1", "by_name.one.token": sensitiveTestValue, "single.token": "", "member.#": "1", "member.123.user": "a",
		}, "by_name.*.token, login.password"},
		{"map", "heroku_addon", nil, map[string]string{"config_var_values.%": "1", "config_var_values.KEY": sensitiveTestValue}, "config_var_values"},
		{"empty map", "heroku_addon", nil, map[string]string{"config_var_values.%": "0"}, ""},
		{"not a credential", "launchdarkly_environment", nil, map[string]string{"client_side_id": "public", "api_key": sensitiveTestValue}, "api_key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := sensitiveTestSchema()
			computed := func(ty cty.Type) *configschema.Attribute {
				return &configschema.Attribute{Type: ty, Computed: true, Sensitive: true}
			}
			schema.ResourceTypes["heroku_addon"] = configschema.Schema{Block: &configschema.Block{
				Attributes: map[string]*configschema.Attribute{"config_var_values": computed(cty.Map(cty.String))}}}
			schema.ResourceTypes["launchdarkly_environment"] = configschema.Schema{Block: &configschema.Block{
				Attributes: map[string]*configschema.Attribute{"api_key": computed(cty.String), "client_side_id": computed(cty.String)}}}
			r := sensitiveTestResource(tc.kind, "one", `{"id":"1"}`)
			r.Item, r.InstanceState.Attributes = tc.item, tc.attributes
			want := ""
			if tc.want != "" {
				want = "[WARN] " + tc.kind + ".tfer--one: the generated state contains sensitive values: " + tc.want + "\n"
			}
			if got := reviewLog(t, schema, r); got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

// Common headers are not worth a warning about sensitive values.
func TestPlainHeadersAreNotReported(t *testing.T) {
	item := map[string]any{
		"plain_headers": map[string]any{"Content-Type": "application/json"},
		"headers":       map[string]any{"Accept": "*/*", "Authorization": "a"},
		"text":          map[string]any{"headers": "X-Token=a"},
		"data":          map[string]any{"user-agent": "a"},
		"sink": []any{map[string]any{
			"custom_headers": []any{map[string]any{"header": "Content-Type", "value": "application/json"}},
			"signed_headers": []any{map[string]any{"header": "X-Token", "value": "a"}},
		}},
	}
	for path, want := range map[string]bool{
		"plain_headers": false, "headers": true, "text.headers": true, "data": true, "absent": false,
		"sink.custom_headers": false, "sink.signed_headers": true,
	} {
		if got := holdsSensitiveValue(item, strings.Split(path, ".")); got != want {
			t.Errorf("%s: reported = %t, want %t", path, got, want)
		}
	}
}
