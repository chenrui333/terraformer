// SPDX-License-Identifier: Apache-2.0

package review

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/upgrade"
)

// A vault makes random secrets and remembers them.
type vault struct {
	*rand.Rand
	values []string // in values, keys, IDs and files that only have values
	names  []string // in addresses, folders and aliases, which the private report has
}

func (v *vault) text(letters string) string {
	b := make([]byte, 12+v.IntN(20))
	for i := range b {
		b[i] = letters[v.IntN(len(letters))]
	}
	return "z" + string(b)
}

func (v *vault) value() string {
	s := v.text([]string{"abcdefghijklmnopqrstuvwxyz0123456789", "ABCDEFabcdef0123456789+/=_-", "abc.:/@,|#;"}[v.IntN(3)])
	v.values = append(v.values, s)
	return s
}

func (v *vault) name() string {
	s := v.text("abcdefghijklmnopqrstuvwxyz0123456789_")
	v.names = append(v.names, s)
	return s
}

// expression writes a value of any form around secrets.
func (v *vault) expression(depth int) string {
	switch n := v.IntN(12); {
	case n < 3 || depth > 2:
		return fmt.Sprintf("%q", v.value())
	case n == 3:
		return "<<EOT\n" + v.value() + "\n{\n}\nEOT"
	case n == 4:
		return fmt.Sprintf("[%s, %s]", v.expression(5), v.expression(5))
	case n == 5:
		return fmt.Sprintf("{ %q = %s, (var.%s) = 1 }", v.value(), v.expression(5), v.name())
	case n == 6:
		return fmt.Sprintf("{\n %q = %s\n}", v.value(), v.expression(5))
	case n == 7:
		return fmt.Sprintf("\"%s${var.%s}\"", v.value(), v.name())
	case n == 8:
		return fmt.Sprintf("aws_vpc.%s.id", v.name())
	case n == 9:
		return fmt.Sprintf("jsonencode({ a = %q })", v.value())
	case n == 10:
		return fmt.Sprintf("\"{\\\"%s\\\": [1, \\\"%s\\\"]}\"", v.value(), v.value())
	default:
		return "null"
	}
}

func (v *vault) arguments(depth int) string {
	text := ""
	for _, name := range []string{"ami", "user_data", "tags", "password", "policy", "script", "manifest"} {
		if v.IntN(2) == 0 {
			text += name + " = " + v.expression(0) + "\n"
		}
	}
	for _, block := range []string{"root_block_device", "ebs_block_device"} {
		for range v.IntN(3) {
			if depth < 2 {
				text += block + " {\n" + v.arguments(depth+1) + "}\n"
			}
		}
	}
	return text
}

type secretItem struct{ typ, name, id, body, source, alias, module, index string }

func (v *vault) folder(t *testing.T, items []secretItem) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), v.name())
	dir := filepath.Join(root, v.name())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	e := evidence{t, dir}
	requirement := fmt.Sprintf("terraform {\n required_providers {\n  aws = {\n   source = %q\n   version = %q\n  }\n }\n}\nvariable %q {\n default = %q\n}\n", v.value()+"/aws", v.value(), v.name(), v.value())
	config := ""
	if v.IntN(3) == 0 {
		config = requirement
	}
	var resources []object
	for _, i := range items {
		alias := ""
		if i.alias != "" {
			alias = "provider = aws." + i.alias + "\n"
		}
		config += fmt.Sprintf("resource %q %q {\n%s%s}\n", i.typ, i.name, alias, i.body)
		if v.IntN(3) == 0 {
			config += fmt.Sprintf("import {\n to = %s.%s\n id = %q\n}\n", i.typ, i.name, v.value())
		}
		if v.IntN(4) == 0 {
			config += fmt.Sprintf("moved {\n from = %s.%s\n to = %s.%s\n}\n", i.typ, v.name(), i.typ, i.name)
		}
		r := object{"mode": "managed", "type": i.typ, "name": i.name, "provider": fmt.Sprintf(`provider["%s/%s/aws"].%s`, i.source, i.source, i.alias),
			"instances": []object{{"attributes": object{"id": i.id, "arn": "arn:aws:x:us-east-1:" + i.source + ":" + i.id, "secret": v.value(),
				"config_vars": object{v.value(): v.value()}, "manifest": object{"value": object{"kind": v.value(), "metadata": object{"name": v.value()}}}}}}}
		if i.module != "" {
			r["module"] = "module." + i.module
		}
		if i.index != "" {
			r["instances"].([]object)[0]["index_key"] = i.index
		}
		resources = append(resources, r)
	}
	e.write("main.tf", config)
	e.write("terraform.tfstate", object{"version": 4, "lineage": v.value(), "outputs": object{v.name(): object{"value": v.value()}}, "resources": append([]object{}, resources...)})
	e.write(".terraformer-manifest.json", object{"version": 1, "owner": v.value(), "sha256": object{"main.tf": v.value()}, "shared_names": object{v.name(): v.name()}})
	return root
}

func (v *vault) items() (items []secretItem) {
	for _, typ := range []string{"aws_instance", "aws_db_instance", "heroku_app", "newrelic_synthetics_script_monitor", "kubernetes_manifest", "aws_iam_policy", "private_thing"} {
		i := secretItem{typ: typ, name: v.name(), id: v.value(), body: v.arguments(0), source: v.value()}
		if v.IntN(3) == 0 {
			i.alias = v.name()
		}
		if v.IntN(4) == 0 {
			i.module = v.name()
		}
		if v.IntN(4) == 0 {
			i.index = v.name()
		}
		items = append(items, i)
	}
	return items
}

// damage cuts or changes one input, so that the reader fails in many places.
func (v *vault) damage(t *testing.T, root string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "*", "*"))
	if err != nil || len(files) == 0 {
		t.Fatal("no files", err)
	}
	file := files[v.IntN(len(files))]
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	at := v.IntN(len(data))
	if v.IntN(2) == 0 {
		data = data[:at]
	} else {
		data[at] = "{}[]\"\n\x00="[v.IntN(8)]
	}
	if err := os.WriteFile(file, data, 0o600); err != nil { //nolint:gosec // in a folder of the test
		t.Fatal(err)
	}
}

// Whatever the files have, no report and no message shows a value, an ID, an
// address or a folder. The private report has addresses, but never a value.
func TestUpgradeNeverShowsSecrets(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6)) //nolint:gosec // repeatable input
	codes := make(map[string]bool)
	for i := range 200 {
		v := &vault{Rand: r}
		old := v.items()
		next := slices.Clone(old)
		for j := range next {
			switch r.IntN(7) {
			case 0:
				next[j].body = v.arguments(0)
			case 1:
				next[j].name = v.name()
			case 2:
				next[j].id = v.value()
			case 3:
				next[j].module = v.name()
			case 4:
				next[j].alias = v.name()
			case 5:
				next[j].source = v.value()
			}
		}
		before, after := v.folder(t, old), v.folder(t, next)
		if r.IntN(3) == 0 {
			v.damage(t, []string{before, after}[r.IntN(2)])
		}
		e := evidence{t, t.TempDir()}
		var changes []object
		for _, o := range next {
			if o.module == "" {
				changes = append(changes, change(o.typ+"."+o.name, o.typ, o.name, object{"id": o.id, "ami": v.value(), "tags": object{v.value(): v.value()}}, object{"id": o.id, "user_data": v.value(), "tags": object{v.value(): v.value()}}, "update"))
			}
		}
		plan := mustJSON(t, planOf(object{"variables": object{v.name(): object{"value": v.value()}}}, changes...))
		if r.IntN(3) == 0 {
			plan = plan[:r.IntN(len(plan))]
		}
		args := []string{"upgrade-review", "--old", before, "--new", after, "--plan", e.write("plan.json", plan)}
		if r.IntN(5) == 0 {
			args = append(args, "--new-state", filepath.Join(before, v.name()))
		}
		private := filepath.Join(e.dir, "private.json")
		var private1 []byte
		for n, format := range []string{"json", "markdown", "html"} {
			var out bytes.Buffer
			more := []string{"--format", format}
			if n == 0 {
				more = append(more, "--private-report", private)
			}
			_, message := execute(&out, append(slices.Clone(args), more...)...)
			for _, secret := range slices.Concat(v.values, v.names) {
				if strings.Contains(out.String(), secret) || strings.Contains(message, secret) {
					_, after, _ := strings.Cut(out.String(), secret)
					before := strings.TrimSuffix(out.String(), secret+after)
					t.Fatalf("case %d: %s or its message %q shows %q after ...%s", i, format, message, secret, before[max(0, len(before)-200):])
				}
			}
			if n == 0 && message == "" {
				var err error
				if private1, err = os.ReadFile(private); err != nil {
					t.Fatal(err)
				}
				var report upgrade.Report
				if err := json.Unmarshal(out.Bytes(), &report); err != nil {
					t.Fatal(err)
				}
				for _, f := range report.Inferred.Findings {
					codes[f.Code] = true
				}
				for _, c := range report.Unsupported {
					codes[c.Code] = true
				}
			}
		}
		for _, secret := range v.values {
			if bytes.Contains(private1, []byte(secret)) {
				t.Fatalf("case %d: the private report shows the value %q", i, secret)
			}
		}
	}
	// The test proves little unless these paths ran.
	for _, code := range []string{"changed-value", "argument-removed", "changed-address", "changed-provider-source", "changed-provider-alias", "expression", "credential-value", "import-id-form"} {
		if !codes[code] {
			t.Errorf("no input led to %s", code)
		}
	}
}

func TestUpgradeKubernetesManifests(t *testing.T) {
	build := func(version, name, size string) *output {
		body := object{"apiVersion": "canary.example/" + version, "kind": "Canary", "metadata": object{"name": name, "namespace": "canary"}, "spec": object{"size": size}}
		return (&output{}).add("kubernetes_manifest", "canary", object{"manifest": object{"value": body, "type": []any{"object", object{}}}},
			fmt.Sprintf("manifest = {\n apiVersion = \"canary.example/%s\"\n kind = \"Canary\"\n metadata = {\n name = %q\n }\n spec = {\n size = %s\n }\n }", version, name, size))
	}
	r := reviewUpgrade(t, 0, "--old", build("v1", "canary-a", "3").folder(t), "--new", build("v1", "canary-a", "3").folder(t))
	expect(t, &r.Inferred)
	r = reviewUpgrade(t, 2, "--old", build("v1", "canary-a", "3").folder(t), "--new", build("v1", "canary-a", "5").folder(t))
	expect(t, &r.Inferred, "changed-value unknown kubernetes_manifest manifest x1")
	// Another version of the API is the same object. Another name is not.
	r = reviewUpgrade(t, 2, "--old", build("v1beta1", "canary-a", "3").folder(t), "--new", build("v1", "canary-a", "3").folder(t))
	expect(t, &r.Inferred, "changed-value unknown kubernetes_manifest manifest x1")
	r = reviewUpgrade(t, 2, "--old", build("v1", "canary-a", "3").folder(t), "--new", build("v1", "canary-b", "3").folder(t))
	expect(t, &r.Inferred, "address-collision replace kubernetes_manifest x1")
	// The provider can store the types of the values as text or number.
	r = reviewUpgrade(t, 3, "--old", build("v1", "canary-a", "3").folder(t), "--new", build("v1", "canary-a", `"3"`).folder(t))
	expectUnsupported(t, &r, "form-only kubernetes_manifest manifest x1 open1")
	// Without a name, there is no identity.
	unnamed := build("v1", "canary-a", "3")
	unnamed.resources[0]["instances"] = []object{{"attributes": object{"manifest": object{"value": object{"kind": "Canary"}}}}}
	r = reviewUpgrade(t, 3, "--old", unnamed.folder(t), "--new", build("v1", "canary-a", "3").folder(t))
	if !slices.Contains(gaps(&r), "old no-identity") {
		t.Error(gaps(&r))
	}
}
