// SPDX-License-Identifier: Apache-2.0

package review

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/upgrade"
)

// Each test here is an input that once gave a report without a finding or a
// gap, although an apply would create, change or destroy something.

// tree writes several output folders below one root. A nil state leaves the
// state file out.
func tree(t *testing.T, folders map[string]*output) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "canary-tree")
	for name, o := range folders {
		from := filepath.Join(copyOf(t, o), "canary", "service")
		to := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// apart moves the state of a folder to a separate file and drops the manifest.
func apart(t *testing.T, root, folder string) string {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(folder))
	file := filepath.Join(t.TempDir(), "canary.tfstate")
	if err := os.Rename(filepath.Join(dir, "terraform.tfstate"), file); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, ".terraformer-manifest.json")); err != nil {
		t.Fatal(err)
	}
	return file
}

func vpc(name string, number int) *output {
	return (&output{}).add("aws_vpc", name, object{"id": fmt.Sprintf("vpc-0123456789abcde%02x", number)}, "cidr_block")
}

func planOf(edit object, changes ...object) object {
	p := object{"format_version": "1.2", "terraform_version": "1.15.0", "planned_values": object{}, "resource_changes": append([]object{}, changes...)}
	for key, value := range edit {
		p[key] = value
	}
	return p
}

// kept is a resource that the plan does not change.
func kept(typ, name string, attributes object) object {
	return change(typ+"."+name, typ, name, attributes, attributes, "no-op")
}

func keptVPC(name string, number int) object {
	return kept("aws_vpc", name, object{"id": fmt.Sprintf("vpc-0123456789abcde%02x", number)})
}

func TestUpgradeReportsNewObjects(t *testing.T) {
	next := vpc("canary", 0).add("aws_subnet", "canary_b", object{"id": "subnet-0123456789abcdef0"}, "vpc_id")
	r := reviewUpgrade(t, 2, "--old", vpc("canary", 0).folder(t), "--new", next.folder(t))
	expect(t, &r.Inferred, "new-object create aws_subnet new x1")
	// Without any state, a new address is all that shows.
	old, after := tree(t, map[string]*output{"a": vpc("canary", 0)}), tree(t, map[string]*output{"a": next})
	apart(t, old, "a")
	apart(t, after, "a")
	r = reviewUpgrade(t, 3, "--old", old, "--new", after)
	expect(t, &r.Inferred, "new-address unknown aws_subnet new x1")
}

func TestUpgradeCollisionInSeparateState(t *testing.T) {
	group := func(id string) *output {
		return (&output{}).add("aws_security_group", "canary", object{"id": id}, "name")
	}
	old := tree(t, map[string]*output{"aws/sg": group("sg-0123456789abcdef0")})
	next := tree(t, map[string]*output{"aws/sg": group("sg-0123456789abcdef1")})
	state := apart(t, next, "aws/sg")
	r := reviewUpgrade(t, 2, "--old", old, "--new", next, "--new-state", state)
	expect(t, &r.Inferred, "address-collision replace aws_security_group x1")
}

func TestUpgradeRefusesStateAsPlan(t *testing.T) {
	e := evidence{t, t.TempDir()}
	root := vpc("canary", 0)
	for name, content := range map[string]object{
		"terraform show -json": {"format_version": "1.0", "terraform_version": "1.14.0", "values": object{"root_module": object{}}},
		"nothing planned":      {"format_version": "1.0", "terraform_version": "1.14.0"},
	} {
		r := reviewUpgrade(t, 3, "--old", root.folder(t), "--new", root.folder(t), "--plan", e.write("canary.json", content))
		if r.Planned != nil || !slices.Contains(gaps(&r), "new unreadable-plan") {
			t.Errorf("%s: planned %v, %v", name, r.Planned, gaps(&r))
		}
	}
}

func TestUpgradePlanCoverage(t *testing.T) {
	e := evidence{t, t.TempDir()}
	folders := map[string]*output{"aws/vpc": vpc("canary", 0), "aws/rds": (&output{}).add("aws_rds_cluster", "canary", object{"id": "canary-db", "arn": canaryARN, "engine": "aurora-mysql"})}
	first := e.write("canary-1.json", planOf(nil, keptVPC("canary", 0)))
	second := e.write("canary-2.json", planOf(nil, kept("aws_rds_cluster", "canary", object{"id": "canary-db", "arn": canaryARN})))
	r := reviewUpgrade(t, 0, "--old", tree(t, folders), "--new", tree(t, folders), "--plan", first, "--plan", second)
	expect(t, r.Planned)
	// One plan covers one folder.
	r = reviewUpgrade(t, 3, "--old", tree(t, folders), "--new", tree(t, folders), "--plan", first)
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state", "new not-planned"}) {
		t.Error(got)
	}
	// Two regions with the same addresses need two plans.
	regions := map[string]*output{"us/vpc": vpc("canary", 0), "eu/vpc": vpc("canary", 1)}
	r = reviewUpgrade(t, 3, "--old", tree(t, regions), "--new", tree(t, regions), "--plan", first)
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state", "new not-planned"}) {
		t.Error(got)
	}
	again := e.write("canary-3.json", planOf(object{"timestamp": "canary"}, keptVPC("canary", 0)))
	r = reviewUpgrade(t, 3, "--old", tree(t, regions), "--new", tree(t, regions), "--plan", first, "--plan", again)
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state"}) {
		t.Error(got)
	}
	// Two states that both have the object need a plan each.
	both := map[string]*output{"us/vpc": vpc("canary", 0), "eu/vpc": vpc("canary", 0)}
	r = reviewUpgrade(t, 3, "--old", tree(t, both), "--new", tree(t, map[string]*output{"us/vpc": vpc("canary", 0)}), "--plan", first)
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state", "new ambiguous-identity"}) {
		t.Error(got)
	}
	other := e.write("canary-4.json", planOf(nil, keptVPC("canary", 1)))
	r = reviewUpgrade(t, 0, "--old", tree(t, regions), "--new", tree(t, regions), "--plan", first, "--plan", other)
	expect(t, r.Planned)
}

// A plan inside of the new folder uses the new state. It cannot show what
// happens to the old one.
func TestUpgradePlanOfTheNewState(t *testing.T) {
	e := evidence{t, t.TempDir()}
	run := func(want int, old, next *output, changes ...object) upgrade.Report {
		return reviewUpgrade(t, want, "--old", old.folder(t), "--new", next.folder(t), "--plan", e.write("canary.json", planOf(nil, changes...)))
	}
	r := run(3, vpc("canary_old", 0), vpc("canary_new", 0), keptVPC("canary_new", 0))
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state"}) {
		t.Error(got)
	}
	// Same addresses and IDs, but the new state lost the config vars.
	const id = "01234567-89ab-cdef-0123-456789abcdef"
	vars := object{"CANARY_ONE": "canary", "CANARY_TWO": "canary"}
	old := (&output{}).add("heroku_app", "canary", object{"id": id, "config_vars": vars}, "name", "config_vars = {}")
	next := (&output{}).add("heroku_app", "canary", object{"id": id, "config_vars": nil}, "name")
	r = run(3, old, next, kept("heroku_app", "canary", object{"id": id, "config_vars": nil}))
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state"}) {
		t.Error(got)
	}
	r = run(2, old, next, kept("heroku_app", "canary", object{"id": id, "config_vars": vars}))
	expect(t, r.Planned)
	// The plan knows a resource that the old state does not have.
	r = run(3, vpc("canary", 0), vpc("canary", 0).add("aws_vpc", "canary_b", object{"id": "vpc-0123456789abcdef1"}), keptVPC("canary", 0),
		kept("aws_vpc", "canary_b", object{"id": "vpc-0123456789abcdef1"}))
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state"}) {
		t.Error(got)
	}
}

// Terraform destroys by default, OpenTofu does not.
func TestUpgradeRemovedBlocks(t *testing.T) {
	old := func() *output { return vpc("canary_a", 0).add("aws_db_instance", "canary", object{"id": "db-CANARY"}) }
	for lifecycle, want := range map[string][]string{
		"":                                 {"removed-block destroy aws_db_instance x1"},
		"lifecycle { destroy = true }":     {"removed-block destroy aws_db_instance x1"},
		"lifecycle { destroy = var.keep }": {"removed-block destroy aws_db_instance x1"},
		"lifecycle {\n }":                  {"removed-block destroy aws_db_instance x1"},
		"lifecycle { destroy = false }":    nil,
	} {
		next := vpc("canary_a", 0)
		fmt.Fprintf(&next.config, "removed {\n  from = aws_db_instance.canary\n  %s\n}\n", lifecycle)
		code := 2
		if want == nil {
			code = 0
		}
		r := reviewUpgrade(t, code, "--old", old().folder(t), "--new", next.folder(t))
		expect(t, &r.Inferred, want...)
		if (r.Declared == 1) != (want == nil) {
			t.Errorf("%q: declared %d", lifecycle, r.Declared)
		}
	}
}

func TestUpgradeLinkedFolders(t *testing.T) {
	folders := map[string]*output{"aws/vpc": vpc("canary", 0)}
	old := tree(t, folders)
	if err := os.Symlink(vpc("canary", 1).folder(t), filepath.Join(old, "aws", "rds")); err != nil {
		t.Skip(err)
	}
	r := reviewUpgrade(t, 3, "--old", old, "--new", tree(t, folders))
	if got := gaps(&r); !slices.Equal(got, []string{"old linked-file"}) {
		t.Error(got)
	}
	// Folders that only look private and states with other names.
	old = tree(t, map[string]*output{"aws/vpc": vpc("canary", 0), ".canary/vpc": vpc("canary_b", 1)})
	r = reviewUpgrade(t, 2, "--old", old, "--new", tree(t, folders))
	expect(t, &r.Inferred, "omitted destroy aws_vpc unknown x1")
	old = tree(t, folders)
	if err := os.Rename(filepath.Join(vpc("canary", 1).folder(t), "canary", "service", "terraform.tfstate"), filepath.Join(old, "canary.tfstate")); err != nil {
		t.Fatal(err)
	}
	r = reviewUpgrade(t, 3, "--old", old, "--new", tree(t, folders))
	if got := gaps(&r); !slices.Equal(got, []string{"old ignored-state"}) {
		t.Error(got)
	}
}

// Equal attributes in two folders can be two accounts.
func TestUpgradeEqualObjectsInTwoAccounts(t *testing.T) {
	policy := func() *output {
		return (&output{}).add("aws_iam_role_policy", "canary", object{"id": "canary:inline", "policy": "canary"}, "policy")
	}
	both := func() string { return tree(t, map[string]*output{"canary-a": policy(), "canary-b": policy()}) }
	r := reviewUpgrade(t, 2, "--old", both(), "--new", both())
	expect(t, &r.Inferred, "repeated-identity unknown aws_iam_role_policy x2", "repeated-identity unknown aws_iam_role_policy new x2")
	r = reviewUpgrade(t, 3, "--old", both(), "--new", tree(t, map[string]*output{"canary-a": policy()}))
	expect(t, &r.Inferred, "repeated-identity unknown aws_iam_role_policy x2")
	if got := gaps(&r); !slices.Equal(got, []string{"new ambiguous-identity"}) {
		t.Error(got)
	}
}

func TestUpgradeSmallIDIsNoProof(t *testing.T) {
	rule := func(name, group string) *output {
		return (&output{}).add("vultr_firewall_rule", name, object{"id": "1", "firewall_group_id": group}, "port")
	}
	r := reviewUpgrade(t, 2, "--old", rule("canary_a", "canary-1").folder(t), "--new", rule("canary_b", "canary-2").folder(t))
	expect(t, &r.Inferred, "possible-move replace vultr_firewall_rule x1")
	r = reviewUpgrade(t, 2, "--old", rule("canary_a", "canary-1").folder(t), "--new", rule("canary_b", "canary-1").folder(t))
	expect(t, &r.Inferred, "changed-address replace vultr_firewall_rule x1")
}

func TestUpgradeMergedFolders(t *testing.T) {
	old := tree(t, map[string]*output{"vpc": vpc("canary", 0).add("aws_vpc", "canary_b", object{"id": "vpc-0123456789abcdeff"}), "sg": (&output{}).add("aws_security_group", "canary", object{"id": "sg-0123456789abcdef0"})})
	merged := vpc("canary", 0).add("aws_vpc", "canary_b", object{"id": "vpc-0123456789abcdeff"}).add("aws_security_group", "canary", object{"id": "sg-0123456789abcdef0"})
	r := reviewUpgrade(t, 2, "--old", old, "--new", tree(t, map[string]*output{"all": merged}))
	expect(t, &r.Inferred, "changed-folder destroy aws_security_group x1")
	r = reviewUpgrade(t, 2, "--old", tree(t, map[string]*output{"all": merged}), "--new", old)
	expect(t, &r.Inferred, "changed-folder destroy aws_security_group x1")
}

func TestUpgradeHidesArgumentsOfUnlistedTypes(t *testing.T) {
	old := (&output{}).add("acme_widget", "canary", object{"id": "canary"}, "falcon_launch_code_id")
	next := (&output{}).add("acme_widget", "canary", object{"id": "canary"})
	args := []string{"--old", old.folder(t), "--new", next.folder(t)}
	r := reviewUpgrade(t, 2, args...)
	expect(t, &r.Inferred, "argument-removed unknown  x1")
	var out bytes.Buffer
	if execute(&out, append([]string{"upgrade-review"}, args...)...); strings.Contains(out.String(), "falcon") {
		t.Error("printed an argument of an unlisted type")
	}
}

func TestUpgradePartlyIgnoredMap(t *testing.T) {
	const id = "01234567-89ab-cdef-0123-456789abcdef"
	old := (&output{}).add("heroku_app", "canary", object{"id": id, "config_vars": object{"A": "canary", "B": "canary"}}, `config_vars = { A = 1, B = 2 }`)
	for ignored, want := range map[string][]string{
		`[config_vars["A"]]`:           {"entries-removed update heroku_app config_vars x1"},
		"[name, config_vars[\"A\"]]":   {"entries-removed update heroku_app config_vars x1"},
		`[config_vars]`:                nil,
		"[\n name,\n config_vars,\n ]": nil,
	} {
		next := (&output{}).add("heroku_app", "canary", object{"id": id}, `config_vars = { A = 1 }`, "lifecycle {\n ignore_changes = "+ignored+"\n }")
		code := 2
		if want == nil {
			code = 0
		}
		r := reviewUpgrade(t, code, "--old", old.folder(t), "--new", next.folder(t))
		expect(t, &r.Inferred, want...)
	}
}

// An outcome has reasons for a type, not for an object.
func TestUpgradeOutcomeIsOnlyAPossibleReason(t *testing.T) {
	e := evidence{t, t.TempDir()}
	outcome := func(published bool) string {
		return e.write("canary.json", object{"version": 1, "terraformer": "0.23.0", "complete": true, "published": published, "scopes": []object{{"reasons": []object{
			{"code": "ownership", "effect": "skipped", "type": "aws_sqs_queue"}}, "services": []object{}}}})
	}
	old := vpc("canary", 0).add("aws_sqs_queue", "canary", object{"id": "canary"})
	r := reviewUpgrade(t, 2, "--old", old.folder(t), "--new", vpc("canary", 0).folder(t), "--outcome", outcome(true))
	expect(t, &r.Inferred, "omitted destroy aws_sqs_queue unknown possibly ownership x1")
	r = reviewUpgrade(t, 3, "--old", old.folder(t), "--new", vpc("canary", 0).folder(t), "--outcome", outcome(false))
	if got := gaps(&r); !slices.Equal(got, []string{"new incomplete-import"}) {
		t.Error(got)
	}
}

// Go ends an overflowing stack with exit 2, which would mean findings.
func TestUpgradeDeepNesting(t *testing.T) {
	const depth = 2000
	next := vpc("canary", 0)
	next.config.WriteString("resource \"aws_vpc\" \"canary_deep\" {\n" + strings.Repeat("a {\n", depth) + strings.Repeat("}\n", depth) + "}\n")
	r := reviewUpgrade(t, 3, "--old", vpc("canary", 0).folder(t), "--new", next.folder(t))
	if got := gaps(&r); !slices.Contains(got, "new unreadable-configuration") {
		t.Error(got)
	}
}

// The layout that 0.21.0 wrote: docdb holds the Aurora clusters of rds too.
func TestUpgradeDatabaseFolders(t *testing.T) {
	cluster := func(o *output, typ, name, engine string) *output {
		return o.add(typ, name, object{"id": name, "arn": "arn:aws:rds:us-east-1:111111111111:cluster:" + name, "engine": engine}, "engine")
	}
	aurora := func(o *output, typ string) *output {
		return cluster(cluster(o, typ, "canary-a", "aurora-mysql"), typ, "canary-b", "aurora-postgresql")
	}
	old := tree(t, map[string]*output{"aws/rds": aurora(&output{}, "aws_rds_cluster"), "aws/docdb": cluster(aurora(&output{}, "aws_docdb_cluster"), "aws_docdb_cluster", "canary-c", "docdb")})
	next := tree(t, map[string]*output{"aws/rds": aurora(&output{}, "aws_rds_cluster"), "aws/docdb": cluster(&output{}, "aws_docdb_cluster", "canary-c", "docdb")})
	r := reviewUpgrade(t, 2, "--old", old, "--new", next)
	expect(t, &r.Inferred, "duplicate-owner destroy aws_docdb_cluster wrong-service x2", "duplicate-owner destroy aws_rds_cluster keep x2", "wrong-service destroy aws_docdb_cluster aws_rds_cluster x2", "several-owners destroy aws_rds_cluster wrong-service new x2")
}

// drifted is an entry of resource_drift: what a refresh found.
func drifted(typ string, before, after any) object {
	action := "update"
	if after == nil {
		action = "delete"
	}
	return change(typ+".canary", typ, "canary", before, after, action)
}

// Old output is often months old. A refresh then finds deleted and changed
// objects, and the plan is still right.
func TestUpgradePlanAfterDrift(t *testing.T) {
	const id = "vpc-0123456789abcdef0"
	e := evidence{t, t.TempDir()}
	queue := object{"id": "canary-queue"}
	old := (&output{}).add("aws_vpc", "canary", object{"id": id, "tags": object{"canary": "canary"}}).add("aws_sqs_queue", "canary", queue)
	next := (&output{}).add("aws_vpc", "canary", object{"id": id, "tags": object{}})
	live := object{"id": id, "tags": object{}}
	drift := []object{drifted("aws_vpc", object{"id": id, "tags": object{"canary": "canary"}}, live), drifted("aws_sqs_queue", queue, nil)}
	plan := e.write("canary.json", planOf(object{"resource_drift": drift}, kept("aws_vpc", "canary", live)))
	r := reviewUpgrade(t, 2, "--old", old.folder(t), "--new", next.folder(t), "--plan", plan)
	expect(t, r.Planned, "already-gone none aws_sqs_queue x1")
	expect(t, &r.Inferred, "omitted destroy aws_sqs_queue unknown x1")
	// The same plan without its drift did not start from the old state.
	plan = e.write("canary.json", planOf(nil, kept("aws_vpc", "canary", live)))
	r = reviewUpgrade(t, 3, "--old", old.folder(t), "--new", next.folder(t), "--plan", plan)
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state"}) {
		t.Error(got)
	}
}

// Terraform must replace a tainted object and delete a deposed one. A plan that
// does not is a plan of another state.
func TestUpgradePlanOfTaintedState(t *testing.T) {
	const id, leftover = "i-0123456789abcdef0", "i-0123456789abcdef1"
	e := evidence{t, t.TempDir()}
	next := (&output{}).add("aws_instance", "canary", object{"id": id})
	replaced := change("aws_instance.canary", "aws_instance", "canary", object{"id": id}, object{}, "delete", "create")
	deposed := change("aws_instance.canary", "aws_instance", "canary", object{"id": leftover}, nil, "delete")
	deposed["deposed"] = "01234567"
	for name, tc := range map[string]struct {
		instances []object
		changes   []object
		exit      int
	}{
		"tainted, new state": {[]object{{"status": "tainted", "attributes": object{"id": id}}}, []object{kept("aws_instance", "canary", object{"id": id})}, 3},
		"tainted, old state": {[]object{{"status": "tainted", "attributes": object{"id": id}}}, []object{replaced}, 2},
		"deposed, new state": {[]object{{"attributes": object{"id": id}}, {"deposed": "01234567", "attributes": object{"id": leftover}}}, []object{kept("aws_instance", "canary", object{"id": id})}, 3},
		"deposed, old state": {[]object{{"attributes": object{"id": id}}, {"deposed": "01234567", "attributes": object{"id": leftover}}}, []object{kept("aws_instance", "canary", object{"id": id}), deposed}, 2},
	} {
		old := (&output{}).add("aws_instance", "canary", object{"id": id})
		old.resources[0]["instances"] = tc.instances
		r := reviewUpgrade(t, tc.exit, "--old", old.folder(t), "--new", next.folder(t), "--plan", e.write("canary.json", planOf(nil, tc.changes...)))
		if got := gaps(&r); (tc.exit == 3) != slices.Equal(got, []string{"old plan-other-state"}) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Following the advice for a new object must settle the finding.
func TestUpgradeImportBlocks(t *testing.T) {
	const id = "subnet-0123456789abcdef0"
	e := evidence{t, t.TempDir()}
	next := func(block string) *output {
		o := vpc("canary", 0).add("aws_subnet", "canary_b", object{"id": id})
		o.config.WriteString(block)
		return o
	}
	imported := kept("aws_subnet", "canary_b", object{"id": id})
	imported["change"].(object)["importing"] = object{"id": id}
	plan := e.write("canary.json", planOf(nil, keptVPC("canary", 0), imported))
	r := reviewUpgrade(t, 0, "--old", vpc("canary", 0).folder(t), "--new", next("import {\n  to = aws_subnet.canary_b\n  id = \""+id+"\"\n}\n").folder(t), "--plan", plan)
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
	for _, block := range []string{"import {\n  to = aws_subnet.canary_b\n  id = var.canary\n}\n", "import {\n  to = aws_subnet.canary_b\n  id = \"${var.canary}\"\n}\n", "import {\n  to = aws_subnet.canary_c\n  id = \"canary\"\n}\n"} {
		r = reviewUpgrade(t, 2, "--old", vpc("canary", 0).folder(t), "--new", next(block).folder(t))
		expect(t, &r.Inferred, "new-object create aws_subnet new x1")
	}
}

// Without the old state, a new object at an old address is not new.
func TestUpgradeWithoutOldState(t *testing.T) {
	folders := func() map[string]*output {
		return map[string]*output{"vpc": vpc("canary", 0), "sg": (&output{}).add("aws_security_group", "canary", object{"id": "sg-0123456789abcdef0"})}
	}
	for _, stateless := range [][]string{{"vpc", "sg"}, {"vpc"}} {
		old := tree(t, folders())
		for _, folder := range stateless {
			apart(t, old, folder)
		}
		r := reviewUpgrade(t, 3, "--old", old, "--new", tree(t, folders()))
		expect(t, &r.Inferred)
		if got := gaps(&r); !slices.Equal(got, []string{"old state-missing", "new address-only"}) {
			t.Error(got)
		}
	}
	// A new address can be a new object or a new name.
	old := tree(t, map[string]*output{"vpc": vpc("canary", 0)})
	apart(t, old, "vpc")
	r := reviewUpgrade(t, 3, "--old", old, "--new", tree(t, map[string]*output{"vpc": vpc("canary_b", 0)}))
	expect(t, &r.Inferred, "address-missing unknown aws_vpc x1", "new-address unknown aws_vpc new x1")
}

// A block that two state files have cannot be matched to an object, but its
// address is not new.
func TestUpgradeUnclearAddress(t *testing.T) {
	old := tree(t, map[string]*output{"vpc": vpc("canary", 0)})
	extra := apart(t, tree(t, map[string]*output{"vpc": vpc("canary", 1)}), "vpc")
	again := apart(t, tree(t, map[string]*output{"vpc": vpc("canary", 2)}), "vpc")
	apart(t, old, "vpc")
	r := reviewUpgrade(t, 3, "--old", old, "--old-state", extra, "--old-state", again, "--new", tree(t, map[string]*output{"vpc": vpc("canary", 0)}))
	for _, f := range r.Inferred.Findings {
		if f.Code == "new-address" || f.Code == "new-object" {
			t.Errorf("%+v", f)
		}
	}
	r = reviewUpgrade(t, 3, "--old", old, "--old-state", extra, "--old-state", again, "--new", tree(t, map[string]*output{"vpc": vpc("canary", 0).add("aws_subnet", "canary_n", object{"id": "subnet-0123456789abcdef0"})}))
	if !slices.ContainsFunc(r.Inferred.Findings, func(f upgrade.Finding) bool { return f.Code == "new-address" }) {
		t.Errorf("%+v", r.Inferred.Findings)
	}
}

// The removed block belongs to the folder that had the object, and the import
// block to the one that has it now.
func TestUpgradeImportInAnotherFolder(t *testing.T) {
	const id = "sg-0123456789abcdef0"
	group := func() *output { return (&output{}).add("aws_security_group", "canary", object{"id": id}) }
	const removed = "removed {\n  from = aws_security_group.canary\n  lifecycle {\n    destroy = false\n  }\n}\n"
	const imported = "import {\n  to = aws_security_group.canary\n  id = \"" + id + "\"\n}\n"
	review := func(exit int, first, second string) upgrade.Report {
		both := vpc("canary", 0).add("aws_security_group", "canary", object{"id": id})
		a, b := vpc("canary", 0), group().add("aws_vpc", "canary_b", object{"id": "vpc-0123456789abcde01"}, "cidr_block")
		a.config.WriteString(first)
		b.config.WriteString(second)
		return reviewUpgrade(t, exit, "--old", tree(t, map[string]*output{"a": both, "b": vpc("canary_b", 1)}), "--new", tree(t, map[string]*output{"a": a, "b": b}))
	}
	r := review(0, removed, imported)
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
	for _, blocks := range [][2]string{{"", ""}, {removed, ""}, {"", imported}, {"", removed + imported}} {
		r = review(2, blocks[0], blocks[1])
		expect(t, &r.Inferred, "changed-folder destroy aws_security_group x1")
	}
}

// An object that is forgotten under its old type and imported under the new one
// is settled, but for its arguments. The import alone settles nothing: the old
// address is still there.
func TestUpgradeImportUnderNewType(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	old := (&output{}).add("cloudflare_record", "canary", object{"id": id}).folder(t)
	next := func(more string) string {
		o := (&output{}).add("cloudflare_dns_record", "canary", object{"id": id})
		o.config.WriteString("import {\n  to = cloudflare_dns_record.canary\n  id = \"canary/" + id + "\"\n}\n" + more)
		return o.folder(t)
	}
	r := reviewUpgrade(t, 3, "--old", old, "--new", next(""))
	expect(t, &r.Inferred, "changed-type replace cloudflare_record cloudflare_dns_record x1")
	r = reviewUpgrade(t, 3, "--old", old, "--new", next("removed {\n  from = cloudflare_record.canary\n  lifecycle {\n    destroy = false\n  }\n}\n"))
	expectUnsupported(t, &r, "other-type cloudflare_record x1 open1")
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
}

func TestUpgradeUnreadableFolder(t *testing.T) {
	old := tree(t, map[string]*output{"vpc": vpc("canary", 0), "canary-closed": vpc("canary", 1)})
	closed := filepath.Join(old, "canary-closed")
	if err := os.WriteFile(filepath.Join(closed, "canary.tfstate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(closed, 0o444); err != nil { // can be listed, but not entered
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	if _, err := os.Stat(filepath.Join(closed, "canary.tfstate")); err == nil {
		t.Skip("this user or system ignores the mode")
	}
	r := reviewUpgrade(t, 3, "--old", old, "--new", tree(t, map[string]*output{"vpc": vpc("canary", 0)}))
	if !slices.Contains(gaps(&r), "old unreadable-folder") {
		t.Error(gaps(&r))
	}
}

// The two flags can name different levels of the same tree.
func TestUpgradeFolderLevels(t *testing.T) {
	names := func(value string, more ...string) *output {
		o := (&output{}).add("aws_iam_role_policy", "canary", object{"id": "canary:inline", "policy": value})
		if len(more) != 0 {
			o.add("aws_vpc", "canary", object{"id": more[0]})
		}
		return o
	}
	r := reviewUpgrade(t, 0, "--old", tree(t, map[string]*output{"iam": names("canary-1")}), "--new", tree(t, map[string]*output{"aws/iam": names("canary-2")}))
	expect(t, &r.Inferred)
	const proof = "vpc-0123456789abcdef0"
	r = reviewUpgrade(t, 0, "--old", tree(t, map[string]*output{"left": names("canary-1", proof)}), "--new", tree(t, map[string]*output{"right": names("canary-2", proof)}))
	expect(t, &r.Inferred)
	r = reviewUpgrade(t, 2, "--old", tree(t, map[string]*output{"us/iam": names("canary-1")}), "--new", tree(t, map[string]*output{"eu/iam": names("canary-2")}))
	expect(t, &r.Inferred, "possible-move replace aws_iam_role_policy x1")
}

// 0.21.0 wrote arguments that the provider does not accept together.
func TestUpgradeLeftOutArguments(t *testing.T) {
	instance := func(arguments string) string {
		o := (&output{}).add("aws_instance", "canary", object{"id": "i-0123456789abcdef0"})
		config := strings.Replace(o.config.String(), "\n}", "\n"+arguments+"}", 1)
		o.config.Reset()
		o.config.WriteString(config)
		return o.folder(t)
	}
	const block = "  primary_network_interface {\n    network_interface_id = \"canary\"\n  }\n"
	const settings = "  subnet_id = \"canary\"\n  vpc_security_group_ids = [\"canary\"]\n"
	r := reviewUpgrade(t, 2, "--old", instance(block+settings+"  security_groups = [\"canary\"]\n"), "--new", instance(settings))
	expect(t, &r.Inferred, "argument-removed none aws_instance primary_network_interface rejected x1", "argument-removed none aws_instance security_groups rejected x1")
	r = reviewUpgrade(t, 2, "--old", instance(settings+"  security_groups = [\"canary\"]\n"), "--new", instance(settings))
	expect(t, &r.Inferred, "argument-removed none aws_instance security_groups changes-outside x1")
	r = reviewUpgrade(t, 2, "--old", instance(block+settings), "--new", instance(block))
	expect(t, &r.Inferred, "argument-removed none aws_instance subnet_id rejected x1", "argument-removed none aws_instance vpc_security_group_ids rejected x1")
	r = reviewUpgrade(t, 2, "--old", instance("  ipv6_address_count = 1\n  ipv6_addresses = [\"canary\"]\n"), "--new", instance("  ipv6_addresses = [\"canary\"]\n"))
	expect(t, &r.Inferred, "argument-removed none aws_instance ipv6_address_count rejected x1")
	database := func(arguments string) string {
		o := (&output{}).add("aws_db_instance", "canary", object{"id": "canary"})
		o.config.Reset()
		o.config.WriteString("resource \"aws_db_instance\" \"canary\" {\n" + arguments + "}\n")
		return o.folder(t)
	}
	r = reviewUpgrade(t, 2, "--old", database("  availability_zone = \"canary\"\n"), "--new", database(""))
	expect(t, &r.Inferred, "argument-removed none aws_db_instance availability_zone changes-outside x1")
	r = reviewUpgrade(t, 2, "--old", instance(settings), "--new", instance(""))
	expect(t, &r.Inferred, "argument-removed unknown aws_instance subnet_id x1", "argument-removed unknown aws_instance vpc_security_group_ids x1")
}

// advice returns what the report says about findings with a code and rule.
func advice(t *testing.T, s *upgrade.Section, code, rule string) string {
	t.Helper()
	for _, f := range s.Findings {
		if f.Code == code && f.Rule == rule {
			return f.Action
		}
	}
	t.Errorf("no %s with rule %q", code, rule)
	return ""
}

// Advice that is right for one reason can be harmful for another.
func TestUpgradeAdviceFollowsTheRule(t *testing.T) {
	with := func(typ string, arguments ...string) string {
		return (&output{}).add(typ, "canary", object{"id": "canary"}, arguments...).folder(t)
	}
	for _, tc := range []struct{ typ, argument, rule, want, never string }{
		{"aws_db_instance", "availability_zone", "changes-outside", "Leave it out", "Add the argument"},
		{"heroku_app", "config_vars = { CANARY = 1 }", "credential", "docs/heroku.md", "Add the argument"},
		{"aws_vpc", "tags", "", "Add the argument", "Leave it out"},
	} {
		old, next := with(tc.typ, tc.argument), with(tc.typ)
		r := reviewUpgrade(t, 2, "--old", old, "--new", next)
		if got := advice(t, &r.Inferred, "argument-removed", tc.rule); !strings.Contains(got, tc.want) || strings.Contains(got, tc.never) {
			t.Errorf("%s: %s", tc.typ, got)
		}
		for _, format := range []string{"markdown", "html"} {
			var out bytes.Buffer
			if code, diagnostic := execute(&out, "upgrade-review", "--old", old, "--new", next, "--format", format); code != 0 || !strings.Contains(out.String(), tc.want) || strings.Contains(out.String(), tc.never) {
				t.Errorf("%s: %d %s %s", format, code, diagnostic, out.String())
			}
		}
	}
	const id = "vpc-0123456789abcde00"
	e := evidence{t, t.TempDir()}
	gone := change("aws_vpc.canary", "aws_vpc", "canary", object{"id": id}, nil, "delete")
	made := change("aws_vpc.canary_b", "aws_vpc", "canary_b", nil, object{}, "create")
	r := reviewUpgrade(t, 2, "--old", vpc("canary", 0).folder(t), "--new", vpc("canary_b", 0).folder(t), "--plan", e.write("canary.json", planOf(nil, gone, made)))
	if got := advice(t, r.Planned, "planned-destroy", "still-imported"); !strings.Contains(got, "moved block") {
		t.Error(got)
	}
}

// A skip that the user accepted needs no second import.
func TestUpgradeAcceptedSkips(t *testing.T) {
	e := evidence{t, t.TempDir()}
	row := func(accepted bool) object {
		return object{"code": "credential", "effect": "skipped", "type": "kubernetes_secret_v1", "expected": false, "accepted": accepted}
	}
	service := func(status string, rows ...object) object {
		return object{"service": "canary", "status": status, "complete": false, "reasons": rows}
	}
	file := func(published bool, limits []object, services ...object) string {
		return e.write("canary.json", object{"version": 1, "terraformer": "0.23.0", "complete": false, "published": published, "limits": limits,
			"scopes": []object{{"complete": false, "reasons": []object{}, "services": services}}})
	}
	stopped := []object{{"code": "stopped-early", "text": "canary"}}
	for name, tc := range map[string]struct {
		exit    int
		outcome func() string
	}{
		"accepted":     {0, func() string { return file(true, nil, service("published", row(true))) }},
		"not accepted": {3, func() string { return file(true, nil, service("published", row(true), row(false))) }},
		"no reason":    {3, func() string { return file(true, nil, service("published")) }},
		"another one":  {3, func() string { return file(true, nil, service("published", row(true)), service("published")) }},
		"failed":       {3, func() string { return file(true, nil, service("failed", row(true))) }},
		"withheld":     {3, func() string { return file(false, nil, service("withheld", row(true))) }},
		"no part": {3, func() string {
			return e.write("canary.json", object{"version": 1, "complete": false, "published": true, "scopes": []object{{"complete": true, "reasons": []object{}, "services": []object{}}}})
		}},
		"stopped": {3, func() string { return file(true, stopped, service("published", row(true))) }},
	} {
		t.Run(name, func(t *testing.T) {
			reviewUpgrade(t, tc.exit, "--old", vpc("canary", 0).folder(t), "--new", vpc("canary", 0).folder(t), "--outcome", tc.outcome())
		})
	}
}

// With credentials of another account, a refresh finds nothing. That does not
// mean that everything is gone.
func TestUpgradePlanOfAnotherAccount(t *testing.T) {
	const id = "vpc-0123456789abcde00"
	e := evidence{t, t.TempDir()}
	plan := e.write("canary.json", planOf(object{"resource_drift": []object{drifted("aws_vpc", object{"id": id}, nil)}},
		change("aws_vpc.canary", "aws_vpc", "canary", nil, object{}, "create")))
	r := reviewUpgrade(t, 3, "--old", vpc("canary", 0).folder(t), "--new", vpc("canary", 0).folder(t), "--plan", plan)
	expect(t, r.Planned, "planned-create create aws_vpc x1")
	if got := gaps(&r); !slices.Equal(got, []string{"new plan-misses-object"}) {
		t.Error(got)
	}
	// Another address does not hide it, if only one object can have the ID.
	r = reviewUpgrade(t, 3, "--old", vpc("canary", 0).folder(t), "--new", vpc("canary_b", 0).folder(t), "--plan", e.write("canary.json", planOf(
		object{"resource_drift": []object{drifted("aws_vpc", object{"id": id}, nil)}}, change("aws_vpc.canary_b", "aws_vpc", "canary_b", nil, object{}, "create"))))
	if got := gaps(&r); !slices.Equal(got, []string{"new plan-misses-object"}) {
		t.Error(got)
	}
	policy := func(name string) string {
		return (&output{}).add("aws_iam_role_policy", name, object{"id": "canary:inline"}).folder(t)
	}
	r = reviewUpgrade(t, 2, "--old", policy("canary"), "--new", policy("canary_b"), "--plan", e.write("canary.json", planOf(
		object{"resource_drift": []object{drifted("aws_iam_role_policy", object{"id": "canary:inline"}, nil)}}, change("aws_iam_role_policy.canary_b", "aws_iam_role_policy", "canary_b", nil, object{}, "create"))))
	expect(t, r.Planned, "already-gone none aws_iam_role_policy x1", "planned-create create aws_iam_role_policy x1")
}

// The copy that stays decides what the report says about an object.
func TestUpgradeSeveralCopies(t *testing.T) {
	cluster := func(typ, name string) *output {
		return (&output{}).add(typ, name, object{"id": "canary", "arn": "arn:aws:rds:us-east-1:111111111111:cluster:canary", "engine": "aurora-mysql"}, "engine")
	}
	// Two copies have the right type, so nothing says which one to keep.
	r := reviewUpgrade(t, 2, "--old", tree(t, map[string]*output{"docdb": cluster("aws_docdb_cluster", "canary"), "rds": cluster("aws_rds_cluster", "canary"), "rds-b": cluster("aws_rds_cluster", "canary")}),
		"--new", tree(t, map[string]*output{"rds": cluster("aws_rds_cluster", "canary")}))
	for _, f := range r.Inferred.Findings {
		if f.Rule == "keep" {
			t.Errorf("%+v", f)
		}
	}
	// A wrong or forgotten copy must not hide the new address of the other one.
	r = reviewUpgrade(t, 2, "--old", tree(t, map[string]*output{"docdb": cluster("aws_docdb_cluster", "canary"), "rds": cluster("aws_rds_cluster", "canary")}),
		"--new", tree(t, map[string]*output{"rds": cluster("aws_rds_cluster", "canary_b")}))
	if !slices.ContainsFunc(r.Inferred.Findings, func(f upgrade.Finding) bool { return f.Type == "aws_rds_cluster" && f.Code == "changed-address" }) {
		t.Errorf("%+v", r.Inferred.Findings)
	}
	first := vpc("canary_b", 1)
	first.config.WriteString("removed {\n  from = aws_rds_cluster.canary\n  lifecycle {\n    destroy = false\n  }\n}\n")
	r = reviewUpgrade(t, 2, "--old", tree(t, map[string]*output{"a": cluster("aws_rds_cluster", "canary").add("aws_vpc", "canary_b", object{"id": "vpc-0123456789abcde01"}, "cidr_block"), "b": cluster("aws_rds_cluster", "canary")}),
		"--new", tree(t, map[string]*output{"a": first, "b": cluster("aws_rds_cluster", "canary_c")}))
	expect(t, &r.Inferred, "changed-address replace aws_rds_cluster x1")
}

// The user forgets the wrong copy where it was. The real one is elsewhere.
func TestUpgradeForgottenWrongService(t *testing.T) {
	cluster := func(o *output, typ, name, engine string) *output {
		return o.add(typ, name, object{"id": name, "arn": "arn:aws:rds:us-east-1:111111111111:cluster:" + name, "engine": engine}, "engine")
	}
	old := func(rds bool) string {
		folders := map[string]*output{"docdb": cluster(cluster(&output{}, "aws_docdb_cluster", "canary-a", "aurora-mysql"), "aws_docdb_cluster", "canary-c", "docdb"), "rds": {}}
		if rds {
			cluster(folders["rds"], "aws_rds_cluster", "canary-a", "aurora-mysql")
		}
		return tree(t, folders)
	}
	next := func(block string) string {
		docdb := cluster(&output{}, "aws_docdb_cluster", "canary-c", "docdb")
		docdb.config.WriteString(block)
		return tree(t, map[string]*output{"docdb": docdb, "rds": cluster(&output{}, "aws_rds_cluster", "canary-a", "aurora-mysql")})
	}
	const keep = "removed {\n  from = aws_docdb_cluster.canary-a\n  lifecycle {\n    destroy = false\n  }\n}\n"
	r := reviewUpgrade(t, 2, "--old", old(true), "--new", next(""))
	expect(t, &r.Inferred, "duplicate-owner destroy aws_docdb_cluster wrong-service x1", "duplicate-owner destroy aws_rds_cluster keep x1", "wrong-service destroy aws_docdb_cluster aws_rds_cluster x1",
		"several-owners destroy aws_rds_cluster wrong-service new x1")
	if got := advice(t, &r.Inferred, "duplicate-owner", "keep"); !strings.Contains(got, "Keep this") {
		t.Error(got)
	}
	r = reviewUpgrade(t, 0, "--old", old(true), "--new", next(keep))
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
	// Nothing in the old state manages the real copy yet.
	r = reviewUpgrade(t, 2, "--old", old(false), "--new", next(keep))
	expect(t, &r.Inferred, "new-object create aws_rds_cluster new x1")
	r = reviewUpgrade(t, 2, "--old", old(true), "--new", next("removed {\n  from = aws_docdb_cluster.canary-a\n}\n"))
	expect(t, &r.Inferred, "duplicate-owner destroy aws_docdb_cluster wrong-service x1", "duplicate-owner destroy aws_rds_cluster keep x1", "removed-block destroy aws_docdb_cluster x1",
		"several-owners destroy aws_rds_cluster wrong-service new x1")
}

// One block that was never applied says nothing about other folders.
func TestUpgradeNewObjectsOfOtherFolders(t *testing.T) {
	folders := func(more *output) map[string]*output {
		return map[string]*output{"vpc": vpc("canary", 0), "queues": more}
	}
	queue := func(names ...string) *output {
		o := &output{}
		for _, name := range names {
			o.add("aws_security_group", name, object{"id": "sg-0123456789abcde" + name})
		}
		return o
	}
	draft := folders(queue("f01"))
	draft["vpc"].config.WriteString("resource \"aws_eip\" \"canary\" {\n}\n")
	r := reviewUpgrade(t, 3, "--old", tree(t, draft), "--new", tree(t, folders(queue("f01", "f02"))))
	expect(t, &r.Inferred, "address-missing unknown aws_eip x1", "new-object create aws_security_group new x1")
	// Such a block says nothing about its own folder either, as long as the
	// folder has its state, here or in a separate file.
	more := folders(queue("f01"))
	more["vpc"].add("aws_eip", "canary_n", object{"id": "eipalloc-0123456789abcdef0"})
	separate := tree(t, draft)
	state := apart(t, separate, "vpc")
	for _, args := range [][]string{{"--old", tree(t, draft)}, {"--old", separate, "--old-state", state}} {
		r = reviewUpgrade(t, 3, append(args, "--new", tree(t, more))...)
		expect(t, &r.Inferred, "address-missing unknown aws_eip x1", "new-object create aws_eip new x1")
	}
	// Another folder without its state had an object of the type.
	elsewhere := map[string]*output{"vpc": vpc("canary", 0), "groups": queue("f03")}
	lost := tree(t, elsewhere)
	apart(t, lost, "groups")
	r = reviewUpgrade(t, 3, "--old", lost, "--new", tree(t, map[string]*output{"vpc": vpc("canary", 0).add("aws_security_group", "f02", object{"id": "sg-0123456789abcdef2"})}))
	expect(t, &r.Inferred, "address-missing unknown aws_security_group x1", "new-address unknown aws_security_group new x1")
	// So can a folder that has no counterpart.
	r = reviewUpgrade(t, 3, "--old", lost, "--new", tree(t, map[string]*output{"vpc": vpc("canary", 0), "nets": (&output{}).add("aws_subnet", "canary", object{"id": "subnet-0123456789abcdef0"})}))
	expect(t, &r.Inferred, "address-missing unknown aws_security_group x1", "new-address unknown aws_subnet new x1")
	// A folder without its state can have had the object.
	old := tree(t, folders(queue("f01")))
	apart(t, old, "queues")
	r = reviewUpgrade(t, 3, "--old", old, "--new", tree(t, folders(queue("f01", "f02"))))
	expect(t, &r.Inferred, "new-address unknown aws_security_group new x1")
}

func TestUpgradeTimeoutsOnly(t *testing.T) {
	const id = "vpc-0123456789abcde00"
	e := evidence{t, t.TempDir()}
	was, now := object{"id": id, "cidr_block": "canary", "timeouts": object{"create": nil}}, object{"id": id, "cidr_block": "canary", "timeouts": nil}
	for name, tc := range map[string]struct {
		after, unknown object
		want           []string
	}{
		"only":    {now, object{"tags": object{}}, []string{"planned-update update aws_vpc timeouts-only x1"}},
		"more":    {object{"id": id, "cidr_block": "canary-b", "timeouts": nil}, object{}, []string{"planned-argument update aws_vpc timeouts x1", "planned-update update aws_vpc x1"}},
		"unknown": {now, object{"cidr_block": true}, []string{"planned-argument update aws_vpc timeouts x1", "planned-update update aws_vpc x1"}},
		"none":    {was, object{}, []string{"planned-update update aws_vpc x1"}},
		"nested":  {now, object{"tags": object{"canary": true}}, []string{"planned-argument update aws_vpc timeouts x1", "planned-update update aws_vpc x1"}},
	} {
		t.Run(name, func(t *testing.T) {
			update := change("aws_vpc.canary", "aws_vpc", "canary", was, tc.after, "update")
			update["change"].(object)["after_unknown"] = tc.unknown
			r := reviewUpgrade(t, 2, "--old", vpc("canary", 0).folder(t), "--new", vpc("canary", 0).folder(t), "--plan", e.write("canary.json", planOf(nil, update)))
			expect(t, r.Planned, tc.want...)
		})
	}
}

// Old state has no value for some settings that only the provider uses.
func TestUpgradeProviderSettings(t *testing.T) {
	const id = "i-0123456789abcdef0"
	e := evidence{t, t.TempDir()}
	folder := func() string { return (&output{}).add("aws_instance", "canary", object{"id": id}).folder(t) }
	old, next := folder(), folder()
	for want, after := range map[string]object{
		"planned-update none aws_instance state-only x1": {"id": id, "force_destroy": false},
		"planned-update update aws_instance x1":          {"id": id, "force_destroy": true},
	} {
		update := change("aws_instance.canary", "aws_instance", "canary", object{"id": id, "force_destroy": nil}, after, "update")
		r := reviewUpgrade(t, 2, "--old", old, "--new", next, "--plan", e.write("canary.json", planOf(nil, update)))
		expect(t, r.Planned, want)
	}
	proven := change("aws_instance.canary", "aws_instance", "canary", object{"id": id, "timeouts": object{"create": nil}}, object{"id": id, "timeouts": nil}, "update")
	r := reviewUpgrade(t, 2, "--old", old, "--new", next, "--plan", e.write("canary.json", planOf(nil, proven)))
	expect(t, r.Planned, "planned-update none aws_instance state-only x1")
	update := change("aws_instance.canary", "aws_instance", "canary", object{"id": id, "monitoring": nil}, object{"id": id, "monitoring": false}, "update")
	r = reviewUpgrade(t, 2, "--old", old, "--new", next, "--plan", e.write("canary.json", planOf(nil, update)))
	expect(t, r.Planned, "planned-update update aws_instance x1")
}
