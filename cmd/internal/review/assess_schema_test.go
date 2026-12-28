// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/assurance"
	"github.com/chenrui333/terraformer/internal/schematest"
)

// Absolute, because some tests change the working directory.
var repository, _ = filepath.Abs("../../..")

func readAssuranceDoc(t testing.TB) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repository, "docs", "assurance.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readSchema(t testing.TB, name string) schematest.Schema {
	t.Helper()
	return schematest.Read(t, filepath.Join(repository, "docs", "schemas", name+".schema.json"))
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
	s.Open = true
	for _, problem := range s.Validate(out) {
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

func TestSchemasDescribeTheCode(t *testing.T) {
	report := readSchema(t, "assess-report-v1")
	report.As = map[reflect.Type]reflect.Type{reflect.TypeFor[assurance.Resources](): reflect.TypeFor[[]assurance.Resource]()}
	// Reports of earlier versions lack these, so the schema cannot require them.
	plan := report.Root["$defs"].(object)["plan"].(object)
	for rule, names := range map[string][]any{"report": {"plan", "progress"}, "plan": {"retirement_conditions", "not_visible"}, "group": {"review"}} {
		at := map[string]object{"report": report.Root, "plan": plan, "group": plan["properties"].(object)["groups"].(object)["items"].(object)}[rule]
		at["required"] = append(at["required"].([]any), names...)
	}
	report.Describe(t, reflect.TypeFor[assurance.Report](), report.Root, "report", false)
	manifest := readSchema(t, "assess-manifest-v1")
	manifest.Describe(t, reflect.TypeFor[assessManifest](), manifest.Root, "manifest", true)

	properties := report.Root["properties"].(object)
	var gates []string
	for _, name := range properties["gates"].(object)["items"].(object)["properties"].(object)["name"].(object)["enum"].([]any) {
		gates = append(gates, name.(string))
	}
	if strings.Join(gates, ", ") != assurance.GateList() {
		t.Errorf("gates %v", gates)
	}
	// Diagnostics list the same keys.
	for text, rule := range map[string]object{manifestKeys: manifest.Root, sideKeys: manifest.Root["$defs"].(object)["side"].(object)} {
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
		side(`,"history":[]`):                                       false, // not a key of a side
		`{"version":1,"history":["old.json"],"source":{"inventory":"canary-left.json"},` + right + `}`:                       false,
		`{"version":1,"history":["old.json"],"previous":"","source":{"inventory":"canary-left.json"},` + right + `}`:         false,
		`{"version":1,"history":["old.json"],"previous":"new.json","source":{"inventory":"canary-left.json"},` + right + `}`: true,
		`{"version":1,"history":[""],"previous":"new.json","source":{"inventory":"canary-left.json"},` + right + `}`:         false,
		`{"version":1,"history":[],"source":{"inventory":"canary-left.json"},` + right + `}`:                                 true,
		`{"version":2,"source":{"inventory":"canary-left.json"},` + right + `}`:                                              false,
		`[]`: false,
	} {
		_, _, err := readManifest(e.write("m.json", manifest))
		problems := s.Validate(manifest)
		if (err == nil) != valid || (len(problems) == 0) != valid {
			t.Errorf("%s\nvalid %v; command: %v; schema: %v", manifest, valid, err, problems)
		}
	}
}

func TestDocumentedManifests(t *testing.T) {
	doc := readAssuranceDoc(t)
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
		if problems := s.Validate(example[1]); len(problems) > 0 {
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
	doc := readAssuranceDoc(t)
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
			if problems := manifests.Validate(string(manifest)); len(problems) > 0 {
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
