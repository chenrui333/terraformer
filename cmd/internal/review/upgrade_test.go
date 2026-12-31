// SPDX-License-Identifier: Apache-2.0

package review

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/upgrade"
)

// Every fixture puts these in IDs, names, values, map keys, folders, modules
// and lineages. No public report or message may have them.
var upgradeCanaries = []string{"canary", "CANARY", "111111111111", "0123456789abcdef", "o-canary", "arn:", "us-east-1", "lineage", "/tmp"}

type output struct {
	evidence
	resources []object
	config    strings.Builder
	manifest  object
}

const canaryARN = "arn:aws:rds:us-east-1:111111111111:cluster:canary-db"

// add writes a resource to state and configuration. Arguments are names only,
// with a private value.
func (o *output) add(typ, name string, attributes object, arguments ...string) *output {
	o.resources = append(o.resources, object{"mode": "managed", "type": typ, "name": name, "provider": `provider["registry.terraform.io/canary/canary"]`,
		"instances": []object{{"schema_version": 0, "attributes": attributes}}})
	fmt.Fprintf(&o.config, "resource %q %q {\n", typ, name)
	for _, argument := range arguments {
		if strings.Contains(argument, "=") {
			fmt.Fprintf(&o.config, "  %s\n", argument)
		} else {
			fmt.Fprintf(&o.config, "  %s = \"canary-value\"\n", argument)
		}
	}
	o.config.WriteString("}\n\n")
	return o
}

// folder writes the output below a private folder name and returns its root.
func (o *output) folder(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "canary-output")
	dir := filepath.Join(root, "canary", "service")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	o.evidence = evidence{t, dir}
	o.write("terraform.tfstate", object{"version": 4, "terraform_version": "1.9.0", "serial": 1, "lineage": "", "outputs": object{"canary": object{"value": "canary", "type": "string"}}, "resources": append([]object{}, o.resources...)})
	o.write("resources.tf", o.config.String())
	files := object{"terraform.tfstate": "canary", "resources.tf": "canary"}
	m := object{"version": 1, "owner": "canary", "resources": object{"canary": len(o.resources)}, "sha256": files}
	for key, value := range o.manifest {
		m[key] = value
	}
	o.write(".terraformer-manifest.json", m)
	return root
}

func reviewUpgrade(t *testing.T, want int, args ...string) upgrade.Report {
	t.Helper()
	args = append([]string{"upgrade-review", "--detailed-exitcode"}, args...)
	var texts []string
	for _, format := range []string{"json", "markdown", "html"} {
		var out bytes.Buffer
		code, message := execute(&out, append(args, "--format", format)...)
		if code != want || message != "" {
			t.Fatalf("%s: exit %d, want %d: %s\n%s", format, code, want, message, out.String())
		}
		for _, canary := range upgradeCanaries {
			if strings.Contains(out.String(), canary) {
				t.Errorf("%s disclosed %q:\n%s", format, canary, out.String())
			}
		}
		if lower := strings.ToLower(out.String()); strings.Contains(lower, "safe") {
			t.Errorf("%s calls something safe", format)
		}
		texts = append(texts, out.String())
	}
	s := readSchema(t, "upgrade-review-v1")
	s.Open = true
	for _, problem := range s.Validate(texts[0]) {
		t.Errorf("schema: %s", problem)
	}
	var r upgrade.Report
	if err := json.Unmarshal([]byte(texts[0]), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func describe(section *upgrade.Section) []string {
	if section == nil {
		return nil
	}
	list := []string{}
	for _, f := range section.Findings {
		if f.Meaning == "" || f.Action == "" || f.Number == 0 {
			list = append(list, "incomplete finding "+f.Code)
		}
		s := f.Code + " " + f.Effect + " " + f.Type
		for _, more := range []string{f.NewType, cmp.Or(f.Path, f.Argument), f.Rule} {
			if more != "" {
				s += " " + more
			}
		}
		if f.Possible != "" {
			s += " possibly " + f.Possible
		}
		if f.Side == "new" {
			s += " new"
		}
		list = append(list, fmt.Sprintf("%s x%d", s, f.Resources))
	}
	return list
}

func expect(t *testing.T, section *upgrade.Section, want ...string) {
	t.Helper()
	got := describe(section)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func gaps(r *upgrade.Report) []string {
	list := []string{}
	for _, g := range r.Evidence {
		if g.Meaning == "" || g.Action == "" {
			list = append(list, "unexplained")
		}
		list = append(list, g.Side+" "+g.Code)
	}
	return list
}

func TestUpgradeSchemaDescribesTheCode(t *testing.T) {
	s := readSchema(t, "upgrade-review-v1")
	s.Describe(t, reflect.TypeFor[upgrade.Report](), s.Root, "report", false)
}

func TestUpgradeWithoutFindings(t *testing.T) {
	build := func(reverse bool) *output {
		rows := [][3]string{{"aws_vpc", "canary_a", "vpc-0123456789abcdef0"}, {"cloudflare_dns_record", "canary_b", "0123456789abcdef0123456789abcdef"}, {"vultr_firewall_rule", "canary_c", "1"}}
		if reverse {
			slices.Reverse(rows)
		}
		o := &output{}
		for _, row := range rows {
			o.add(row[0], row[1], object{"id": row[2], "name": "canary"}, "name")
		}
		return o
	}
	r := reviewUpgrade(t, 0, "--old", build(false).folder(t), "--new", build(true).folder(t))
	if r.Result != upgrade.NoFindings || r.Old.Resources != 3 || r.New.Resources != 3 || r.Planned != nil {
		t.Errorf("%+v", r)
	}
	expect(t, &r.Inferred)
}

// Provider 5.4.2 keeps config vars that the configuration does not set, and
// removes those that a partial list leaves out (docs/heroku.md).
func TestUpgradeHeroku(t *testing.T) {
	const id = "01234567-89ab-cdef-0123-456789abcdef"
	old := func() *output {
		return (&output{}).add("heroku_app", "canary_app", object{"id": id, "config_vars": object{"CANARY_ONE": "canary", "CANARY_TWO": "canary"}},
			"name", `config_vars = { CANARY_ONE = "canary", CANARY_TWO = "canary" }`)
	}
	app := func(arguments ...string) *output {
		return (&output{}).add("heroku_app", "canary_app", object{"id": id}, append([]string{"name"}, arguments...)...)
	}
	for name, tc := range map[string]struct {
		new  *output
		exit int
		want []string
	}{
		"left out": {app(), 2, []string{"argument-removed none heroku_app config_vars credential x1"}},
		"null":     {app("config_vars = null"), 2, []string{"argument-removed none heroku_app config_vars credential x1"}},
		"a part":   {app(`config_vars = { CANARY_ONE = "canary" }`), 2, []string{"entries-removed update heroku_app config_vars x1"}},
		"empty":    {app(`config_vars = {}`), 2, []string{"entries-removed update heroku_app config_vars x1"}},
		"all":      {app(`config_vars = { "CANARY_TWO" = "canary", CANARY_ONE = "canary", CANARY_THREE = "canary" }`), 3, nil},
		"variable": {app(`config_vars = var.canary`), 3, nil},
		"merged":   {app(`config_vars = merge({ CANARY_ONE = 1 }, var.canary)`), 3, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := reviewUpgrade(t, tc.exit, "--old", old().folder(t), "--new", tc.new.folder(t))
			expect(t, &r.Inferred, tc.want...)
			if name == "all" {
				expectUnsupported(t, &r, "credential-value heroku_app config_vars x1 open1")
			} else if tc.exit == 3 && !slices.Contains(gaps(&r), "new undecided-configuration") {
				t.Error(gaps(&r))
			}
		})
	}
	// Without config vars in old state there is nothing to lose.
	r := reviewUpgrade(t, 0, "--old", app().folder(t), "--new", app().folder(t))
	expect(t, &r.Inferred)
	// State from a bucket, without the old configuration.
	root := old().folder(t)
	r = reviewUpgrade(t, 3, "--old-state", filepath.Join(root, "canary", "service", "terraform.tfstate"), "--new", app(`config_vars = { CANARY_ONE = 1 }`).folder(t))
	expect(t, &r.Inferred, "entries-removed update heroku_app config_vars x1")
	if got := gaps(&r); !slices.Equal(got, []string{"old configuration-missing"}) {
		t.Error(got)
	}
}

// Terraformer 0.20.0 and earlier wrote the organization once per account. The
// ID was the account, but the provider reads the ARN of the one organization.
func TestUpgradeOrganizations(t *testing.T) {
	const arn = "arn:aws:organizations::111111111111:organization/o-canary"
	old := &output{}
	for _, name := range []string{"canary_a", "canary_b", "canary_c"} {
		old.add("aws_organizations_organization", name, object{"id": "canary-" + name, "arn": arn}, "feature_set")
	}
	next := (&output{}).add("aws_organizations_organization", "canary_org", object{"id": "o-canary", "arn": arn}, "feature_set")
	r := reviewUpgrade(t, 2, "--old", old.folder(t), "--new", next.folder(t))
	expect(t, &r.Inferred, "duplicate-owner destroy aws_organizations_organization x3", "changed-address replace aws_organizations_organization x1",
		"changed-id unknown aws_organizations_organization x1", "several-owners destroy aws_organizations_organization new x1")
}

// Terraformer 0.21.0 and earlier wrote every cluster as DocumentDB and Neptune.
func TestUpgradeDatabases(t *testing.T) {
	cluster := object{"id": "canary-db", "arn": canaryARN, "engine": "aurora-postgresql"}
	docs := object{"id": "canary-docs", "arn": canaryARN + "-docs", "engine": "docdb"}
	next := (&output{}).add("aws_rds_cluster", "canary_db", cluster).add("aws_docdb_cluster", "canary_docs", docs)
	for name, tc := range map[string]struct {
		old  *output
		want []string
	}{
		"imported three times": {
			(&output{}).add("aws_rds_cluster", "canary_db", cluster).add("aws_docdb_cluster", "canary_db", cluster).
				add("aws_neptune_cluster", "canary_db", cluster).add("aws_docdb_cluster", "canary_docs", docs),
			[]string{"duplicate-owner destroy aws_docdb_cluster wrong-service x1", "duplicate-owner destroy aws_neptune_cluster wrong-service x1", "duplicate-owner destroy aws_rds_cluster keep x1",
				"wrong-service destroy aws_docdb_cluster aws_rds_cluster x1", "wrong-service destroy aws_neptune_cluster aws_rds_cluster x1", "several-owners destroy aws_rds_cluster wrong-service new x1"},
		},
		"only by the wrong service": {
			(&output{}).add("aws_docdb_cluster", "canary_db", cluster).add("aws_docdb_cluster", "canary_docs", docs),
			[]string{"wrong-service destroy aws_docdb_cluster aws_rds_cluster x1"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := reviewUpgrade(t, 2, "--old", tc.old.folder(t), "--new", next.folder(t))
			expect(t, &r.Inferred, tc.want...)
		})
	}
	// The new import did not select rds.
	r := reviewUpgrade(t, 2, "--old", (&output{}).add("aws_docdb_cluster", "canary_db", cluster).folder(t), "--new", (&output{}).add("aws_docdb_cluster", "canary_docs", docs).folder(t))
	expect(t, &r.Inferred, "wrong-service destroy aws_docdb_cluster x1", "new-object create aws_docdb_cluster new x1")
}

func TestUpgradeCloudflare(t *testing.T) {
	const record, filter = "0123456789abcdef0123456789abcdef", "0123456789abcdef0123456789abcdee"
	old := (&output{}).add("cloudflare_record", "canary_a", object{"id": record}, "name", "value").
		add("cloudflare_filter", "canary_f", object{"id": filter}, "expression")
	next := (&output{}).add("cloudflare_dns_record", "canary_a", object{"id": record}, "name", "content")
	r := reviewUpgrade(t, 3, "--old", old.folder(t), "--new", next.folder(t))
	expect(t, &r.Inferred, "changed-type replace cloudflare_record cloudflare_dns_record x1", "removed-integration destroy cloudflare_filter x1")
	expectUnsupported(t, &r, "other-type cloudflare_record x1 open1")
	// The same name is no proof that two types mean one object.
	old = (&output{}).add("aws_iam_role", "canary", object{"id": "canary-name-2024"})
	next = (&output{}).add("aws_iam_group", "canary", object{"id": "canary-name-2024"})
	r = reviewUpgrade(t, 2, "--old", old.folder(t), "--new", next.folder(t))
	expect(t, &r.Inferred, "omitted destroy aws_iam_role unknown x1", "new-object create aws_iam_group new x1")
}

func TestUpgradeSharedNames(t *testing.T) {
	old := (&output{}).add("aws_vpc", "canary", object{"id": "vpc-0123456789abcdef0"}, "cidr_block").
		add("aws_subnet", "canary_s", object{"id": "subnet-0123456789abcdef0"}, `vpc_id = "${aws_vpc.canary.id}"`)
	add := func(first string) *output {
		o := (&output{}).add("aws_vpc", first, object{"id": "vpc-0123456789abcdef1"}, "cidr_block").
			add("aws_vpc", "canary_0", object{"id": "vpc-0123456789abcdef0"}, "cidr_block").
			add("aws_subnet", "canary_s", object{"id": "subnet-0123456789abcdef0"}, "vpc_id = aws_vpc.canary_0.id")
		o.manifest = object{"shared_names": object{"aws_vpc.canary_0": "canary", "aws_vpc." + first: "canary"}}
		return o
	}
	r := reviewUpgrade(t, 2, "--old", old.folder(t), "--new", add("canary_1").folder(t))
	expect(t, &r.Inferred, "changed-address replace aws_vpc shared-name x1", "new-object create aws_vpc new x1")
	if n := r.Inferred.Findings[0].References; n != 1 {
		t.Errorf("%d references", n)
	}
	// Another object now has the old address.
	r = reviewUpgrade(t, 2, "--old", old.folder(t), "--new", add("canary").folder(t))
	expect(t, &r.Inferred, "changed-address replace aws_vpc shared-name x1", "address-collision replace aws_vpc x1")
	// 0.21.0 gave a number to all but the first.
	numbered := (&output{}).add("aws_vpc", "canary_2", object{"id": "vpc-0123456789abcdef0"}, "cidr_block")
	r = reviewUpgrade(t, 2, "--old", numbered.folder(t), "--new", add("canary_1").folder(t))
	expect(t, &r.Inferred, "changed-address replace aws_vpc shared-name x1", "new-object create aws_subnet new x1", "new-object create aws_vpc new x1")
	// A moved block in the new configuration settles it.
	next := add("canary_1")
	next.config.WriteString("moved {\n  from = aws_vpc.canary\n  to = aws_vpc.canary_0\n}\n")
	r = reviewUpgrade(t, 2, "--old", old.folder(t), "--new", next.folder(t))
	expect(t, &r.Inferred, "new-object create aws_vpc new x1")
	if r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
}

func TestUpgradeOmissions(t *testing.T) {
	const keep = "vpc-0123456789abcdef0"
	next := func() *output { return (&output{}).add("aws_vpc", "canary", object{"id": keep}) }
	old := next().add("aws_sagemaker_device_fleet", "canary", object{"id": "canary"}).
		add("aws_ssm_parameter", "canary", object{"id": "canary-p", "type": "SecureString", "value": "canary"}).
		add("aws_sqs_queue", "canary", object{"id": "https://canary"}).
		add("aws_sns_topic", "canary", object{"id": "arn:aws:sns:us-east-1:111111111111:canary"}).
		add("canary_secret_type", "canary", object{"id": "canary"})
	e := evidence{t, t.TempDir()}
	report := func(complete bool) string {
		return e.write(fmt.Sprintf("canary-%t.json", complete), object{"version": 1, "terraformer": "0.23.0", "complete": complete, "scopes": []object{{"reasons": []object{},
			"services": []object{{"service": "canary", "reasons": []object{
				{"code": "permission", "effect": "skipped", "type": "aws_sqs_queue"}, {"code": "canary", "effect": "skipped", "type": "aws_sns_topic"}}}}}}})
	}
	want := []string{"removed-integration destroy aws_sagemaker_device_fleet x1", "omitted destroy aws_ssm_parameter credential x1",
		"omitted destroy aws_sqs_queue unknown possibly permission x1", "omitted destroy aws_sns_topic unknown x1", "omitted destroy  unknown x1"}
	r := reviewUpgrade(t, 2, "--old", old.folder(t), "--new", next().folder(t), "--outcome", report(true))
	expect(t, &r.Inferred, want...)
	if !slices.Contains(r.Versions, upgrade.Version{Side: "new", Tool: "terraformer", Version: "0.23.0"}) {
		t.Error(r.Versions)
	}
	r = reviewUpgrade(t, 3, "--old", old.folder(t), "--new", next().folder(t), "--outcome", report(false))
	if got := gaps(&r); !slices.Equal(got, []string{"new incomplete-import"}) {
		t.Error(got)
	}
	// Without the new state, an object can have another address.
	root := next().folder(t)
	if err := os.Remove(filepath.Join(root, "canary", "service", "terraform.tfstate")); err != nil {
		t.Fatal(err)
	}
	r = reviewUpgrade(t, 3, "--old", next().add("aws_sqs_queue", "canary", object{"id": "canary"}).folder(t), "--new", root)
	expect(t, &r.Inferred, "address-missing unknown aws_sqs_queue x1")
	if got := gaps(&r); !slices.Equal(got, []string{"new address-only", "new missing-file", "new state-missing"}) {
		t.Error(got)
	}
}

func TestUpgradeUnreadableInput(t *testing.T) {
	build := func() *output {
		return (&output{}).add("aws_vpc", "canary", object{"id": "vpc-0123456789abcdef0"}, "cidr_block")
	}
	old := build().folder(t)
	valid := object{"version": 4, "resources": []object{}}
	for name, tc := range map[string]struct {
		file    string
		content any
		want    string
	}{
		"encrypted state":      {"terraform.tfstate", object{"serial": 1, "lineage": "canary", "encrypted_data": "canary", "encryption_version": "v0"}, "unreadable-state"},
		"old state":            {"terraform.tfstate", object{"version": 3, "modules": []object{}}, "unreadable-state"},
		"state without list":   {"terraform.tfstate", object{"version": 4}, "unreadable-state"},
		"cut state":            {"terraform.tfstate", mustJSON(t, valid)[:20], "unreadable-state"},
		"empty state file":     {"terraform.tfstate", "", "unreadable-state"},
		"state without ID":     {"terraform.tfstate", object{"version": 4, "resources": []object{{"mode": "managed", "type": "aws_vpc", "name": "canary", "instances": []object{{"attributes": object{}}}}}}, "no-identity"},
		"cut configuration":    {"resources.tf", "resource \"aws_vpc\" \"canary\" {\n  cidr_block = \"canary", "unreadable-configuration"},
		"binary configuration": {"resources.tf", "\x00\x01canary", "unreadable-configuration"},
		"modules":              {"main.tf", "module \"canary\" {\n  source = \"./canary\"\n}\n", "modules-not-read"},
		"unknown block":        {"main.tf", "canary \"canary\" {\n}\n", "undecided-configuration"},
		"JSON list of bodies":  {"main.tf.json", `{"resource":{"aws_vpc":{"canary_b":[{},{}]}}}`, "unreadable-configuration"},
		"repeated address":     {"main.tf", "resource \"aws_vpc\" \"canary\" {\n}\n", "repeated-address"},
		"override":             {"canary_override.tf", "\n", "undecided-configuration"},
		"manifest":             {".terraformer-manifest.json", "canary", "unreadable-manifest"},
		"missing file":         {".terraformer-manifest.json", object{"version": 1, "sha256": object{"canary.tf": "canary"}}, "missing-file"},
	} {
		t.Run(name, func(t *testing.T) {
			next := build()
			root := next.folder(t)
			next.write(tc.file, tc.content)
			for side, args := range map[string][]string{"new": {"--old", old, "--new", root}, "old": {"--old", root, "--new", old}} {
				r := reviewUpgrade(t, 3, args...)
				if r.Result != upgrade.Incomplete || !slices.Contains(gaps(&r), side+" "+tc.want) {
					t.Errorf("%s: %s, %v", side, r.Result, gaps(&r))
				}
			}
		})
	}
	t.Run("journal", func(t *testing.T) {
		next := build()
		root := next.folder(t)
		if err := os.Mkdir(filepath.Join(next.dir, ".terraformer-publish"), 0o700); err != nil {
			t.Fatal(err)
		}
		r := reviewUpgrade(t, 3, "--old", old, "--new", root)
		if got := gaps(&r); !slices.Equal(got, []string{"new interrupted-publication"}) {
			t.Error(got)
		}
	})
	r := reviewUpgrade(t, 3, "--old", old, "--new", t.TempDir())
	if !slices.Contains(gaps(&r), "new empty-folder") {
		t.Error(gaps(&r))
	}
}

func change(address, typ, name string, before, after any, actions ...string) object {
	return object{"address": address, "mode": "managed", "type": typ, "name": name, "provider_name": "canary",
		"change": object{"actions": actions, "before": before, "after": after, "after_unknown": object{}, "before_sensitive": object{"canary": true}}}
}

func TestUpgradePlan(t *testing.T) {
	const id = "01234567-89ab-cdef-0123-456789abcdef"
	const first, second = "vpc-0123456789abcdef0", "vpc-0123456789abcdef1"
	vars := object{"CANARY_ONE": "canary", "CANARY_TWO": "canary"}
	next := (&output{}).add("heroku_app", "canary", object{"id": id}, `config_vars = { CANARY_ONE = "canary" }`).
		add("aws_rds_cluster", "canary", object{"id": "canary-db", "arn": canaryARN, "engine": "aurora-mysql"}).
		add("aws_vpc", "canary", object{"id": first}).add("aws_vpc", "canary_b", object{"id": second})
	next.config.WriteString("moved {\n  from = aws_vpc.canary_old\n  to = aws_vpc.canary\n}\n")
	old := (&output{}).add("heroku_app", "canary", object{"id": id, "stack": "canary", "config_vars": vars}, "config_vars = var.canary").
		add("aws_docdb_cluster", "canary", object{"id": "canary-db", "arn": canaryARN, "engine": "aurora-mysql"}).
		add("aws_sqs_queue", "canary", object{"id": "canary"}).
		add("aws_vpc", "canary_old", object{"id": first}).add("aws_vpc", "canary_b", object{"id": second})
	old.config.Reset()
	for _, r := range old.resources {
		fmt.Fprintf(&old.config, "resource %q %q {\n}\n", r["type"], r["name"])
	}
	root := old.folder(t)
	e := evidence{t, t.TempDir()}
	replace := change("aws_vpc.canary_b", "aws_vpc", "canary_b", object{"id": second}, object{}, "delete", "create")
	replace["change"].(object)["replace_paths"] = []any{[]any{"cidr_block"}, []any{"tags", "canary"}}
	moved := change("aws_vpc.canary", "aws_vpc", "canary", object{"id": first}, object{"id": first}, "no-op")
	moved["previous_address"] = "aws_vpc.canary_old"
	changes := []object{
		change("heroku_app.canary", "heroku_app", "canary", object{"id": id, "stack": "canary", "config_vars": vars},
			object{"id": id, "stack": nil, "config_vars": object{"CANARY_ONE": "canary"}}, "update"),
		change("aws_docdb_cluster.canary", "aws_docdb_cluster", "canary", object{"id": "canary-db", "arn": canaryARN}, nil, "delete"),
		change("aws_sqs_queue.canary", "aws_sqs_queue", "canary", object{"id": "canary"}, nil, "forget"),
		change("aws_rds_cluster.canary", "aws_rds_cluster", "canary", nil, object{}, "create"), replace, moved,
	}
	plan := func(edit object) object {
		p := object{"format_version": "1.2", "terraform_version": "1.15.0", "variables": object{"canary": object{"value": "canary"}},
			"planned_values": object{"canary": "canary"}, "resource_changes": changes, "errored": false, "complete": true}
		for key, value := range edit {
			if p[key] = value; value == nil {
				delete(p, key)
			}
		}
		return p
	}
	want := []string{
		"planned-update update heroku_app x1", "planned-argument update heroku_app stack x1", "planned-entries update heroku_app config_vars x1",
		"planned-destroy destroy aws_docdb_cluster still-imported x1", "planned-forget none aws_sqs_queue x1", "planned-create create aws_rds_cluster x1",
		"planned-replace replace aws_vpc cidr_block x1", "planned-replace replace aws_vpc tags x1", "planned-move none aws_vpc x1",
	}
	r := reviewUpgrade(t, 2, "--old", root, "--new", copyOf(t, next), "--plan", e.write("canary.json", plan(nil)))
	expect(t, r.Planned, want...)
	expect(t, &r.Inferred, "wrong-service destroy aws_docdb_cluster aws_rds_cluster x1", "omitted destroy aws_sqs_queue unknown x1",
		"entries-removed update heroku_app config_vars x1", "argument-added unknown heroku_app config_vars x1")
	// A plan alone gives planned findings, and the rest is missing evidence.
	r = reviewUpgrade(t, 3, "--old", root, "--plan", e.write("canary.json", plan(nil)))
	if len(r.Planned.Findings) != len(want) {
		t.Error(describe(r.Planned))
	}
	if got := gaps(&r); !slices.Equal(got, []string{"new not-supplied"}) {
		t.Error(got)
	}
	for name, tc := range map[string]struct {
		plan any
		gap  string
		read bool
	}{
		"errored":        {plan(object{"errored": true}), "incomplete-plan", true},
		"not complete":   {plan(object{"complete": false}), "incomplete-plan", true},
		"deferred":       {plan(object{"deferred_changes": []object{{"reason": "canary"}}}), "incomplete-plan", true},
		"other format":   {plan(object{"format_version": "2.0"}), "unreadable-plan", false},
		"state":          {object{"version": 4, "resources": []object{}}, "unreadable-plan", false},
		"cut":            {mustJSON(t, plan(nil))[:1500], "unreadable-plan", false},
		"unknown action": {plan(object{"resource_changes": []object{change("a_b.canary", "aws_vpc", "canary", nil, nil, "canary")}}), "unknown-plan-action", true},
		"other folder":   {plan(object{"resource_changes": []object{change("aws_vpc.x", "aws_vpc", "canary_x", nil, object{}, "create")}}), "plan-mismatch", true},
	} {
		t.Run(name, func(t *testing.T) {
			r := reviewUpgrade(t, 3, "--old", root, "--new", copyOf(t, next), "--plan", e.write("canary.json", tc.plan))
			if !slices.Contains(gaps(&r), "new "+tc.gap) || (r.Planned != nil) != tc.read {
				t.Errorf("%v, planned %v", gaps(&r), r.Planned)
			}
		})
	}
}

func copyOf(t *testing.T, o *output) string {
	t.Helper()
	next := &output{resources: o.resources, manifest: o.manifest}
	next.config.WriteString(o.config.String())
	return next.folder(t)
}

func TestUpgradeIdentity(t *testing.T) {
	// Rule numbers repeat under each parent. Addresses tell them apart.
	rules := func(names ...string) *output {
		o := &output{}
		for i, name := range names {
			o.add("vultr_firewall_rule", name, object{"id": "1", "firewall_group_id": fmt.Sprint("canary", i)}, "port")
		}
		return o
	}
	r := reviewUpgrade(t, 3, "--old", rules("canary_a", "canary_b").folder(t), "--new", rules("canary_a").folder(t))
	if !slices.Contains(gaps(&r), "new ambiguous-identity") {
		t.Errorf("a missing rule went unnoticed: %v", gaps(&r))
	}
	r = reviewUpgrade(t, 2, "--old", rules("canary_a", "canary_b").folder(t), "--new", rules("canary_c", "canary_d").folder(t))
	expect(t, &r.Inferred, "changed-address replace vultr_firewall_rule x2", "repeated-identity unknown vultr_firewall_rule x2", "repeated-identity unknown vultr_firewall_rule new x2")
	// One name in two regions is two objects.
	regions := func(name string) *output {
		return (&output{}).add("aws_cloudwatch_log_group", name+"_1", object{"id": "canary", "arn": "arn:aws:logs:us-east-1:111111111111:log-group:canary"}).
			add("aws_cloudwatch_log_group", name+"_2", object{"id": "canary", "arn": "arn:aws:logs:eu-west-1:111111111111:log-group:canary"})
	}
	r = reviewUpgrade(t, 2, "--old", regions("canary_a").folder(t), "--new", regions("canary_b").folder(t))
	expect(t, &r.Inferred, "changed-address replace aws_cloudwatch_log_group x2")
	// Leftovers of the old state change something with any configuration.
	old := (&output{}).add("aws_vpc", "canary", object{"id": "vpc-0123456789abcdef0"})
	old.resources[0]["instances"] = []object{{"status": "tainted", "attributes": object{"id": "vpc-0123456789abcdef0"}},
		{"deposed": "01234567", "attributes": object{"id": "vpc-0123456789abcdef1"}}}
	r = reviewUpgrade(t, 2, "--old", old.folder(t), "--new", (&output{}).add("aws_vpc", "canary", object{"id": "vpc-0123456789abcdef0"}).folder(t))
	expect(t, &r.Inferred, "tainted replace aws_vpc x1", "deposed destroy aws_vpc x1")
}

func TestUpgradePrivateReport(t *testing.T) {
	old := (&output{}).add("aws_vpc", "canary_a", object{"id": "vpc-0123456789abcdef0", "secret": "hidden-value"}, "cidr_block")
	next := (&output{}).add("aws_vpc", "canary_b", object{"id": "vpc-0123456789abcdef0", "secret": "hidden-value"}, "cidr_block")
	before, after := old.folder(t), next.folder(t)
	private := filepath.Join(t.TempDir(), "canary-private.json")
	args := []string{"upgrade-review", "--old", before, "--new", after, "--private-report", private}
	var out bytes.Buffer
	if code, message := execute(&out, args...); code != 0 || message != "" {
		t.Fatalf("exit %d: %s", code, message)
	}
	data, err := os.ReadFile(private)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"version":1,"findings":[{"number":1,"code":"changed-address","resources":[{"folder":"canary/service","old":"aws_vpc.canary_a","new":"aws_vpc.canary_b"}]}]}`
	if strings.TrimSpace(string(data)) != want || strings.Contains(out.String(), "canary") {
		t.Errorf("private %s\npublic %s", data, out.String())
	}
	if code, message := execute(&out, args...); code != 1 || !strings.Contains(message, "already exists") {
		t.Errorf("exit %d: %s", code, message)
	}
	if err := os.Remove(private); err != nil {
		t.Fatal(err)
	}
	if code, _ := execute(shortWriter{}, args...); code != 1 {
		t.Errorf("exit %d for a short write", code)
	}
	if _, err := os.Stat(private); !os.IsNotExist(err) {
		t.Errorf("kept the private report: %v", err)
	}
}

func TestUpgradeUsage(t *testing.T) {
	root := (&output{}).add("aws_vpc", "canary", object{"id": "canary"}).folder(t)
	state := filepath.Join(root, "canary", "service", "terraform.tfstate")
	missing := filepath.Join(root, "canary-missing")
	plan := evidence{t, t.TempDir()}.write("canary.json", planOf(nil))
	for want, args := range map[string][]string{
		"the same plan is supplied":     {"--old", root, "--plan", plan, "--plan", plan},
		"provide --old or":              {"--new", root},
		"provide --new or":              {"--old", root},
		"cannot open --old: file":       {"--old", missing, "--new", root},
		"cannot open --new-state: file": {"--old", root, "--new-state", missing},
		"cannot open --plan: file":      {"--old", root, "--plan", missing},
		"cannot open --outcome: file":   {"--old", root, "--new", copyOf(t, (&output{}).add("aws_vpc", "canary", object{"id": "canary"})), "--outcome", missing},
		"are the same":                  {"--old", root, "--new", root},
		"supplied twice":                {"--old", root, "--old-state", state, "--new", copyOf(t, &output{})},
		"--old must be a folder":        {"--old", state, "--new", root},
		"--old-state must be a file":    {"--old-state", root, "--new", copyOf(t, &output{})},
		"--format must be":              {"--old", root, "--new", root, "--format", "canary"},
		"takes no arguments":            {"canary"},
		"see upgrade-review --help":     {"--canary"},
		"empty file name in a flag":     {"--old", root, "--plan", ""},
		"empty file name":               {"--old", "", "--new", root},
	} {
		var out bytes.Buffer
		code, message := execute(&out, append([]string{"upgrade-review"}, args...)...)
		if code != 1 || !strings.Contains(message, want) || strings.Contains(message, "canary") || out.Len() != 0 {
			t.Errorf("%v: exit %d, %q", args, code, message)
		}
	}
}

func TestUpgradeIsDeterministicAndReadOnly(t *testing.T) {
	old, next := &output{}, &output{}
	for i := range 40 {
		id := fmt.Sprintf("vpc-0123456789abcde%02x", i)
		old.add("aws_vpc", fmt.Sprint("canary_", i), object{"id": id}, "a", "b", "c")
		next.add("aws_vpc", fmt.Sprint("canary_n", 39-i), object{"id": id}, "b", "d", "e")
	}
	before, after := old.folder(t), next.folder(t)
	files := func() string {
		var list []string
		for _, root := range []string{before, after} {
			tree := os.DirFS(root)
			if err := fs.WalkDir(tree, ".", func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				// Windows updates the entry of a file in its folder late.
				info, err := fs.Stat(tree, path)
				if err != nil {
					return err
				}
				list = append(list, fmt.Sprint(path, info.Mode()))
				if !entry.IsDir() {
					data, err := fs.ReadFile(tree, path)
					if err != nil {
						return err
					}
					list = append(list, fmt.Sprintf("%v %x", info.ModTime(), sha256.Sum256(data)))
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		return strings.Join(list, "\n")
	}
	was := files()
	for _, format := range []string{"json", "markdown", "html"} {
		first := ""
		for range 5 {
			var out bytes.Buffer
			if code, message := execute(&out, "upgrade-review", "--old", before, "--new", after, "--format", format); code != 0 {
				t.Fatal(message)
			}
			if first == "" {
				first = out.String()
			}
			if out.String() != first {
				t.Fatalf("%s differs between runs", format)
			}
		}
	}
	if now := files(); now != was {
		t.Errorf("the command changed its input from\n%s\nto\n%s", was, now)
	}
}
