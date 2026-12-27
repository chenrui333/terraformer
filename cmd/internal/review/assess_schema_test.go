// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/assurance"
)

// schema checks the JSON Schema keywords that docs/schemas uses. An unknown
// keyword is an error, so that the tests cannot skip a rule silently.
type schema struct {
	root object
	// open lists report properties that the schema does not describe.
	open bool
}

// Absolute, because some tests change the working directory.
var repository, _ = filepath.Abs("../../..")

func readDoc(t testing.TB, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repository, "docs", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readSchema(t testing.TB, name string) schema {
	t.Helper()
	var root object
	if err := json.Unmarshal([]byte(readDoc(t, "schemas/"+name+".schema.json")), &root); err != nil {
		t.Fatal(err)
	}
	return schema{root: root}
}

func (s schema) resolve(rule object) object {
	ref, ok := rule["$ref"].(string)
	if !ok {
		return rule
	}
	return s.root["$defs"].(object)[strings.TrimPrefix(ref, "#/$defs/")].(object)
}

func (s schema) validate(data string) []string {
	var value any
	if err := json.Unmarshal([]byte(data), &value); err != nil {
		return []string{err.Error()}
	}
	return s.check(s.root, value, "$")
}

func kindOf(value any) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case object:
		return "object"
	case float64:
		if v == math.Trunc(v) {
			return "integer"
		}
	}
	return "number"
}

func (s schema) check(rule object, value any, at string) []string {
	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, at+": "+fmt.Sprintf(format, args...)) }
	matches := func(rule any) bool { return len(schema{s.root, false}.check(rule.(object), value, at)) == 0 }
	list, _ := value.([]any)
	fields, _ := value.(object)
	text, isText := value.(string)
	number, isNumber := value.(float64)
	for _, keyword := range slices.Sorted(maps.Keys(rule)) {
		want := rule[keyword]
		switch keyword {
		case "$schema", "title", "description", "$defs", "then":
		case "$ref":
			problems = append(problems, s.check(s.resolve(rule), value, at)...)
		case "type":
			if kindOf(value) != want {
				fail("is %s, not %v", kindOf(value), want)
			}
		case "const":
			if !reflect.DeepEqual(value, want) {
				fail("%v is not %v", value, want)
			}
		case "enum":
			if !slices.ContainsFunc(want.([]any), func(v any) bool { return reflect.DeepEqual(v, value) }) {
				fail("unexpected %v", value)
			}
		case "pattern":
			if isText && !regexp.MustCompile(want.(string)).MatchString(text) {
				fail("%q does not match %v", text, want)
			}
		case "minLength":
			if isText && float64(len(text)) < want.(float64) {
				fail("too short")
			}
		case "minimum":
			if isNumber && number < want.(float64) {
				fail("too small")
			}
		case "minItems":
			if list != nil && float64(len(list)) < want.(float64) {
				fail("too few entries")
			}
		case "items":
			for i, v := range list {
				problems = append(problems, s.check(want.(object), v, fmt.Sprintf("%s[%d]", at, i))...)
			}
		case "required":
			for _, key := range want.([]any) {
				if _, ok := fields[key.(string)]; fields != nil && !ok {
					fail("no %v", key)
				}
			}
		case "properties":
			for key, v := range fields {
				if sub, ok := want.(object)[key]; ok {
					problems = append(problems, s.check(sub.(object), v, at+"."+key)...)
				} else if s.open || rule["additionalProperties"] == false {
					fail("undescribed %s", key)
				}
			}
		case "additionalProperties": // with properties
		case "allOf":
			for _, sub := range want.([]any) {
				problems = append(problems, s.check(sub.(object), value, at)...)
			}
		case "anyOf":
			options := want.([]any)
			if i := slices.IndexFunc(options, matches); i < 0 {
				fail("matches no option")
			} else if s.open {
				problems = append(problems, s.check(options[i].(object), value, at)...)
			}
		case "not":
			if matches(want) {
				fail("matches an excluded form")
			}
		case "if":
			if matches(want) {
				problems = append(problems, s.check(rule["then"].(object), value, at)...)
			}
		default:
			fail("the test does not implement %s", keyword)
		}
	}
	return problems
}

// planned decodes the resources of a plan, which the command only writes.
type planned struct {
	assurance.Report
	Plan struct {
		assurance.Plan
		Resources []assurance.Resource `json:"resources"`
	} `json:"plan"`
}

func decodeReport(t testing.TB, out string) planned {
	t.Helper()
	var r planned
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Error(err)
	}
	return r
}

// checkReport applies to every JSON verdict that any test in this package reads.
func checkReport(t testing.TB, out string) {
	t.Helper()
	s := readSchema(t, "assess-report-v1")
	s.open = true
	for _, problem := range s.validate(out) {
		t.Errorf("report does not match its schema: %s", problem)
	}
	r := decodeReport(t, out)
	for _, gap := range r.Evidence.Incomplete {
		if !slices.ContainsFunc(r.Explanations, func(e assurance.Explanation) bool {
			return e.Code == gap.Reason && slices.Contains(e.Sides, gap.Side)
		}) {
			t.Errorf("%s on the %s side is not explained", gap.Reason, gap.Side)
		}
	}
}

// describe compares a Go type with the schema of its encoding.
func (s schema) describe(t *testing.T, kind reflect.Type, rule object, at string, optional bool) {
	rule = s.resolve(rule)
	if kind == reflect.TypeFor[assurance.Resources]() {
		kind = reflect.TypeFor[[]assurance.Resource]()
	}
	if kind.Kind() == reflect.Pointer {
		options, _ := rule["anyOf"].([]any)
		if len(options) != 2 || !reflect.DeepEqual(options[1], object{"type": "null"}) {
			t.Errorf("%s: can be null", at)
			return
		}
		kind, rule = kind.Elem(), s.resolve(options[0].(object))
	}
	want := map[reflect.Kind]string{reflect.Struct: "object", reflect.Slice: "array", reflect.Int: "integer", reflect.String: "string", reflect.Bool: "boolean"}[kind.Kind()]
	var allowed []any
	if values, ok := rule["enum"].([]any); ok {
		allowed = values
	} else if value, ok := rule["const"]; ok {
		allowed = []any{value}
	}
	for _, value := range allowed {
		if kindOf(value) != want {
			t.Errorf("%s: %v is not a %s", at, value, want)
		}
	}
	if allowed == nil && rule["type"] != want {
		t.Errorf("%s: is a %s, but the schema says %v", at, want, rule["type"])
		return
	}
	switch kind.Kind() {
	case reflect.Slice:
		s.describe(t, kind.Elem(), rule["items"].(object), at+"[]", optional)
	case reflect.Struct:
		properties := rule["properties"].(object)
		var names, always []string
		for i := range kind.NumField() {
			tag, options, _ := strings.Cut(kind.Field(i).Tag.Get("json"), ",")
			if !kind.Field(i).IsExported() || tag == "-" {
				continue
			}
			names = append(names, tag)
			if options == "" {
				always = append(always, tag)
			}
			if sub, ok := properties[tag].(object); ok {
				s.describe(t, kind.Field(i).Type, sub, at+"."+tag, optional)
			} else {
				t.Errorf("%s: the schema lacks %s", at, tag)
			}
		}
		for name := range properties {
			if !slices.Contains(names, name) {
				t.Errorf("%s: the code has no %s", at, name)
			}
		}
		var required []string
		for _, name := range rule["required"].([]any) {
			required = append(required, name.(string))
		}
		slices.Sort(required)
		slices.Sort(always)
		if !optional && !slices.Equal(required, always) {
			t.Errorf("%s: always written %v, but the schema requires %v", at, always, required)
		}
	}
}

func TestSchemasDescribeTheCode(t *testing.T) {
	report := readSchema(t, "assess-report-v1")
	// Reports of earlier versions have no plan, so the schema cannot require it.
	required := report.root["required"].([]any)
	report.root["required"] = append(required, "plan")
	report.describe(t, reflect.TypeFor[assurance.Report](), report.root, "report", false)
	manifest := readSchema(t, "assess-manifest-v1")
	manifest.describe(t, reflect.TypeFor[assessManifest](), manifest.root, "manifest", true)

	properties := report.root["properties"].(object)
	var gates []string
	for _, name := range properties["gates"].(object)["items"].(object)["properties"].(object)["name"].(object)["enum"].([]any) {
		gates = append(gates, name.(string))
	}
	if strings.Join(gates, ", ") != assurance.GateList() {
		t.Errorf("gates %v", gates)
	}
	// Diagnostics list the same keys.
	for text, rule := range map[string]object{manifestKeys: manifest.root, sideKeys: manifest.root["$defs"].(object)["side"].(object)} {
		listed := strings.Split(text, ", ")
		slices.Sort(listed)
		if described := slices.Sorted(maps.Keys(rule["properties"].(object))); !slices.Equal(listed, described) {
			t.Errorf("diagnostics list %v, the schema %v", listed, described)
		}
	}
}

// The schema and the command must accept and reject the same manifests.
func TestManifestSchemaAgreesWithTheCommand(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	s := readSchema(t, "assess-manifest-v1")
	const right = `"destination":{"inventory":"canary-right.json"}`
	side := func(more string) string {
		return `{"version":1,"source":{"inventory":"canary-left.json"` + more + `},` + right + `}`
	}
	const states, binding, workspaces = `,"states":["canary-left.tfstate"]`, `,"bindings":["1:aws:` + leftAccount + `:us-east-1"]`, `,"workspaces":"canary-pairs.json"`
	for manifest, valid := range map[string]bool{
		side(""):                                                    true,
		side(states + binding):                                      true,
		side(states + workspaces):                                   true,
		side(`,"states":[],"bindings":[]`):                          true,
		side(`,"workspaces":""`):                                    true,
		side(states + binding + `,"workspaces":""`):                 true,
		side(states + binding + workspaces):                         false,
		side(binding):                                               false,
		side(workspaces):                                            false,
		side(`,"states":[]` + binding):                              false,
		side(`,"states":[""]`):                                      false,
		side(`,"context":[""]`):                                     false,
		side(`,"context":["canary-left.json"]`):                     true,
		side(`,"states":"canary-left.tfstate"`):                     false,
		side(`,"states":null`):                                      false,
		side(`,"state":[]`):                                         false,
		side(`,"States":[]`):                                        false,
		`{"version":1,"source":{"inventory":""},` + right + `}`:     false,
		`{"version":1,"source":{},` + right + `}`:                   false,
		`{"version":1,` + right + `}`:                               false,
		`{"source":{"inventory":"canary-left.json"},` + right + `}`: false,
		`{"version":2,"source":{"inventory":"canary-left.json"},` + right + `}`: false,
		`[]`: false,
	} {
		_, _, err := readManifest(e.write("m.json", manifest))
		problems := s.validate(manifest)
		if (err == nil) != valid || (len(problems) == 0) != valid {
			t.Errorf("%s\nvalid %v; command: %v; schema: %v", manifest, valid, err, problems)
		}
	}
}

func TestDocumentedManifests(t *testing.T) {
	doc := readDoc(t, "assurance.md")
	examples := regexp.MustCompile("(?ms)^```json\n(.*?)^```$").FindAllStringSubmatch(doc, -1)
	smallest := regexp.MustCompile(`(?m)^  (\{.*\})$`).FindStringSubmatch(newAssessCmd().Long)
	if len(examples) < 2 || smallest == nil {
		t.Fatal("examples not found")
	}
	s := readSchema(t, "assess-manifest-v1")
	for _, example := range append(examples, smallest) {
		e := evidence{t, t.TempDir()}
		for _, name := range regexp.MustCompile(`"([\w-]+\.(?:json|tfstate))"`).FindAllStringSubmatch(example[1], -1) {
			e.write(name[1], "{}")
		}
		if problems := s.validate(example[1]); len(problems) > 0 {
			t.Errorf("%s\n%v", example[1], problems)
		}
		if _, _, err := readManifest(e.write("review.json", example[1])); err != nil {
			t.Errorf("%s\n%v", example[1], err)
		}
	}
}

// Replay the walkthrough captures, each compared with the one before it.
func TestCaptureVerdictsMatchTheSchema(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(err)
		}
		t.Skip("needs python3")
	}
	const scenarios = "../../../tests/cli/migrations/captures"
	doc := readDoc(t, "assurance.md")
	root := t.TempDir()
	if out, err := exec.Command(python, "-B", filepath.Join(scenarios, "run.py"), "--write", root).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	files, err := filepath.Glob(filepath.Join(scenarios, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatal("no scenarios")
	}
	manifests := readSchema(t, "assess-manifest-v1")
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var scenario struct {
			Captures []struct {
				Name, Error string
				Assess      struct{ Readiness, Change string }
			}
		}
		if err := json.Unmarshal(data, &scenario); err != nil {
			t.Fatal(err)
		}
		name, baseline := strings.TrimSuffix(filepath.Base(file), ".json"), ""
		for i, c := range scenario.Captures {
			folder := filepath.Join(root, name, fmt.Sprintf("%d-%s", i+1, c.Name))
			path, private := filepath.Join(folder, "assess.json"), filepath.Join(folder, "private.json")
			manifest, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if baseline != "" {
				var m object
				if err := json.Unmarshal(manifest, &m); err != nil {
					t.Fatal(err)
				}
				m["previous"] = baseline
				path = evidence{t, folder}.write("compared.json", m)
			}
			if problems := manifests.validate(string(manifest)); len(problems) > 0 {
				t.Errorf("%s: %v", folder, problems)
			}
			args := []string{"assess", "--resources", "--manifest", path, "--private-report", private}
			if c.Error != "" {
				run(t, 1, args...)
				continue
			}
			r := decodeReport(t, run(t, 0, append(args, "--as-of", fmt.Sprintf("2026-04-%02dT12:00:00Z", i+1))...))
			if r.Change != c.Assess.Change {
				t.Errorf("%s: change %s", folder, r.Change)
			}
			for _, count := range r.Counts {
				if !strings.Contains(doc, "`"+count.Reason+"`") {
					t.Errorf("docs/assurance.md does not explain %s", count.Reason)
				}
			}
			for _, e := range r.Plan.Explanations {
				if !strings.Contains(doc, "`"+e.Code+"`") {
					t.Errorf("docs/assurance.md does not explain %s", e.Code)
				}
			}
			baseline = private
		}
	}
}
