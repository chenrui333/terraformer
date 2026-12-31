// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The arn argument of these types names another object. Two targets can call one
// function, so it proves nothing about the target.
func TestUpgradeARNOfAnotherObject(t *testing.T) {
	const function = "arn:aws:lambda:us-east-1:111111111111:function:canary"
	target := func(o *output, name, id, arn string) *output {
		return o.add("aws_cloudwatch_event_target", name, object{"id": id, "arn": arn}, "rule")
	}
	r := reviewUpgrade(t, 2, "--old", target(&output{}, "canary_a", "canary-nightly-1", function).folder(t), "--new", target(&output{}, "canary_b", "canary-hourly-1", function).folder(t))
	expect(t, &r.Inferred, "omitted destroy aws_cloudwatch_event_target unknown x1", "new-object create aws_cloudwatch_event_target new x1")
	// The same target can call a function in another region.
	r = reviewUpgrade(t, 0, "--old", target(&output{}, "canary", "canary-nightly-1", function).folder(t),
		"--new", target(&output{}, "canary", "canary-nightly-1", strings.Replace(function, "us-east-1", "eu-west-1", 1)).folder(t))
	expect(t, &r.Inferred)
	// Two accounts with equal names and one shared target are two objects.
	both := func() string {
		return tree(t, map[string]*output{"canary-a": target(&output{}, "canary", "canary-nightly-1", function), "canary-b": target(&output{}, "canary", "canary-nightly-1", function)})
	}
	r = reviewUpgrade(t, 2, "--old", both(), "--new", both())
	expect(t, &r.Inferred, "repeated-identity unknown aws_cloudwatch_event_target x2", "repeated-identity unknown aws_cloudwatch_event_target new x2")
	// The provider reads the ARN of the parent into this type.
	version := func(id string) *output {
		return (&output{}).add("aws_secretsmanager_secret_version", "canary_"+id, object{"id": "canary|" + id, "arn": "arn:aws:secretsmanager:us-east-1:111111111111:secret:canary"})
	}
	r = reviewUpgrade(t, 2, "--old", version("a").folder(t), "--new", version("b").folder(t))
	expect(t, &r.Inferred, "omitted destroy aws_secretsmanager_secret_version unknown x1", "new-object create aws_secretsmanager_secret_version new x1")
}

func manifest(name string) object {
	return object{"apiVersion": "canary.example/v1", "kind": "Canary", "metadata": object{"name": name, "namespace": "canary"}}
}

func TestUpgradePlansOfManifests(t *testing.T) {
	build := func(address, name string) *output {
		return (&output{}).add("kubernetes_manifest", address, object{"manifest": object{"value": manifest(name), "type": []any{"object", object{}}}}, "manifest = { kind = \"Canary\" }")
	}
	// A plan has the plain object, without its type.
	planned := func(name string) object { return object{"manifest": manifest(name)} }
	e := evidence{t, t.TempDir()}
	old, next := build("canary", "canary-a"), build("canary", "canary-a")
	r := reviewUpgrade(t, 0, "--old", old.folder(t), "--new", next.folder(t), "--plan", e.write("right.json", planOf(nil, kept("kubernetes_manifest", "canary", planned("canary-a")))))
	expect(t, r.Planned)
	for name, before := range map[string]object{"another object": planned("canary-b"), "no identity": {"manifest": object{"kind": "Canary"}}} {
		r = reviewUpgrade(t, 3, "--old", old.folder(t), "--new", next.folder(t), "--plan", e.write("wrong.json", planOf(nil, kept("kubernetes_manifest", "canary", before))))
		if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state"}) || r.Coverage.Planned != 0 {
			t.Errorf("%s: %v, %+v", name, got, r.Coverage)
		}
	}
	// With another cluster, the refresh finds nothing.
	r = reviewUpgrade(t, 3, "--old", old.folder(t), "--new", next.folder(t), "--plan", e.write("cluster.json", planOf(
		object{"resource_drift": []object{drifted("kubernetes_manifest", planned("canary-a"), nil)}}, change("kubernetes_manifest.canary", "kubernetes_manifest", "canary", nil, object{}, "create"))))
	expect(t, r.Planned, "planned-create create kubernetes_manifest x1")
	if got := gaps(&r); !slices.Equal(got, []string{"new plan-misses-object"}) {
		t.Error(got)
	}
	r = reviewUpgrade(t, 2, "--old", old.folder(t), "--new", build("canary_b", "canary-a").folder(t), "--plan", e.write("moved.json", planOf(nil,
		change("kubernetes_manifest.canary", "kubernetes_manifest", "canary", planned("canary-a"), nil, "delete"), change("kubernetes_manifest.canary_b", "kubernetes_manifest", "canary_b", nil, object{}, "create"))))
	expect(t, r.Planned, "planned-destroy destroy kubernetes_manifest still-imported x1", "planned-create create kubernetes_manifest x1")
}

// A plan that has no ID for an object that has one in state proves no coverage.
func TestUpgradePlanWithoutIdentity(t *testing.T) {
	e := evidence{t, t.TempDir()}
	r := reviewUpgrade(t, 3, "--old", vpc("canary", 0).folder(t), "--new", vpc("canary", 0).folder(t), "--plan", e.write("canary.json", planOf(nil, kept("aws_vpc", "canary", object{"cidr_block": "canary"}))))
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state"}) || r.Coverage.Planned != 0 {
		t.Errorf("%v, %+v", got, r.Coverage)
	}
}

// A moved block can also name another type.
func TestUpgradeMovesBetweenTypes(t *testing.T) {
	const old, next = "kubernetes_config_map", "kubernetes_config_map_v1"
	claim := func(typ, name, blocks string) *output {
		o := (&output{}).add(typ, name, object{"id": "canary/claim"}, "metadata")
		o.config.WriteString(blocks)
		return o
	}
	moved := fmt.Sprintf("moved {\n  from = %s.canary\n  to = %s.canary\n}\n", old, next)
	r := reviewUpgrade(t, 0, "--old", claim(old, "canary", "").folder(t), "--new", claim(next, "canary", moved).folder(t))
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
	r = reviewUpgrade(t, 2, "--old", claim(old, "canary", "").folder(t), "--new", claim(next, "canary_b", moved).folder(t))
	expect(t, &r.Inferred, "changed-type replace "+old+" "+next+" renamed x1")
	// A block cannot move an object to another state.
	const id = "vpc-0123456789abcde01"
	alb, lb := "aws_alb", "aws_lb"
	arn := "arn:aws:elasticloadbalancing:us-east-1:111111111111:loadbalancer/app/canary/1"
	group := func(typ, blocks string, more bool) *output {
		o := (&output{}).add("aws_vpc", "canary_b", object{"id": id}, "cidr_block")
		if more {
			o.add(typ, "canary", object{"id": arn, "arn": arn}, "name")
		}
		o.config.WriteString(blocks)
		return o
	}
	block := "moved {\n  from = aws_alb.canary\n  to = aws_lb.canary\n}\n"
	r = reviewUpgrade(t, 2, "--old", tree(t, map[string]*output{"a": vpc("canary", 0).add(alb, "canary", object{"id": arn, "arn": arn}, "name"), "b": group(alb, "", false)}),
		"--new", tree(t, map[string]*output{"a": vpc("canary", 0), "b": group(lb, block, true)}))
	expect(t, &r.Inferred, "changed-type replace aws_alb aws_lb renamed x1")
}

// Both findings about one database must name the same copy to keep.
func TestUpgradeOwnersOfDatabases(t *testing.T) {
	cluster := func(typ string) *output {
		return (&output{}).add(typ, "canary", object{"id": "canary-db", "arn": canaryARN, "engine": "aurora-mysql"}, "engine")
	}
	r := reviewUpgrade(t, 2, "--old", tree(t, map[string]*output{"docdb": cluster("aws_docdb_cluster"), "rds": cluster("aws_rds_cluster")}), "--new", tree(t, map[string]*output{"rds": cluster("aws_rds_cluster")}))
	expect(t, &r.Inferred, "duplicate-owner destroy aws_docdb_cluster wrong-service x1", "duplicate-owner destroy aws_rds_cluster keep x1",
		"wrong-service destroy aws_docdb_cluster aws_rds_cluster x1", "several-owners destroy aws_rds_cluster wrong-service new x1")
	if got := advice(t, &r.Inferred, "several-owners", "wrong-service"); !strings.Contains(got, "Keep the one with the type of this finding") {
		t.Error(got)
	}
}

// Consumers keep reports of 0.23.0, which had fewer properties.
func TestUpgradeSchemaAcceptsReportsOf023(t *testing.T) {
	r := reviewUpgrade(t, 3, "--old", vpc("canary", 0).folder(t), "--new", vpc("canary_b", 0).folder(t), "--outcome", evidence{t, t.TempDir()}.write("outcome.json", object{"version": 1}))
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var report object
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	delete(report, "unsupported")
	delete(report, "plan_coverage")
	for _, f := range report["inferred"].(object)["findings"].([]any) {
		delete(f.(object), "without_plan")
	}
	for _, problem := range readSchema(t, "upgrade-review-v1").Validate(mustJSON(t, report)) {
		t.Error(problem)
	}
}

// A credential from a variable can be the same one.
func TestUpgradeUndecidedCredentials(t *testing.T) {
	database := func(password string) string {
		return (&output{}).add("newrelic_synthetics_script_monitor", "canary", object{"id": "canary"},
			"location_private {\n guid = \"canary\"\n vse_password = "+password+"\n }").folder(t)
	}
	r := reviewUpgrade(t, 3, "--old", database("var.canary"), "--new", database("var.canary"))
	expectUnsupported(t, &r, "expression newrelic_synthetics_script_monitor location_private.vse_password x1 open1")
	r = reviewUpgrade(t, 3, "--old", database(`"canary-a"`), "--new", database(`"canary-b"`))
	expectUnsupported(t, &r, "credential-value newrelic_synthetics_script_monitor location_private.vse_password x1 open1")
}

// A moved block says nothing about the arguments.
func TestUpgradeValuesOfMovesBetweenTypes(t *testing.T) {
	const old, next = "kubernetes_config_map", "kubernetes_config_map_v1"
	moved := fmt.Sprintf("moved {\n  from = %s.canary\n  to = %s.canary\n}\n", old, next)
	claim := func(typ, data, provider, blocks string) string {
		o := (&output{}).add(typ, "canary", object{"id": "canary/claim"}, "data = {\n key = "+data+"\n }")
		o.resources[0]["provider"] = `provider["registry.terraform.io/` + provider + `"]`
		o.config.WriteString(blocks)
		return o.folder(t)
	}
	before := claim(old, `"canary-a"`, "hashicorp/kubernetes", "")
	r := reviewUpgrade(t, 0, "--old", before, "--new", claim(next, `"canary-a"`, "hashicorp/kubernetes", moved))
	expect(t, &r.Inferred)
	r = reviewUpgrade(t, 2, "--old", before, "--new", claim(next, `"canary-b"`, "hashicorp/kubernetes", moved))
	expect(t, &r.Inferred, "changed-value unknown "+old+" "+next+" data x1")
	r = reviewUpgrade(t, 3, "--old", before, "--new", claim(next, "var.canary", "hashicorp/kubernetes", moved))
	expectUnsupported(t, &r, "expression "+old+" data x1 open1")
	r = reviewUpgrade(t, 2, "--old", before, "--new", claim(next, `"canary-a"`, "canary/kubernetes", moved))
	expect(t, &r.Inferred, "changed-provider-source unknown "+old+" "+next+" x1")
}

// The plan names the new type, but it started from a state with the old one.
func TestUpgradeDeclaredCloudflareMove(t *testing.T) {
	const id, other = "0123456789abcdef0123456789abcdef", "0123456789abcdef0123456789abcdee"
	e := evidence{t, t.TempDir()}
	old := (&output{}).add("cloudflare_record", "canary", object{"id": id, "value": "canary"}, "name", "value").folder(t)
	o := (&output{}).add("cloudflare_dns_record", "canary", object{"id": id, "content": "canary"}, "name", "content")
	o.config.WriteString("moved {\n  from = cloudflare_record.canary\n  to = cloudflare_dns_record.canary\n}\n")
	next := o.folder(t)
	// Only a plan can compare arguments of two schemas.
	r := reviewUpgrade(t, 3, "--old", old, "--new", next)
	expect(t, &r.Inferred)
	expectUnsupported(t, &r, "other-type cloudflare_record x1 open1")
	if r.Declared != 1 || r.Result != "incomplete" {
		t.Errorf("declared %d, %s", r.Declared, r.Result)
	}
	plan := func(id string) string {
		c := kept("cloudflare_dns_record", "canary", object{"id": id, "content": "canary"})
		c["previous_address"] = "cloudflare_record.canary"
		return e.write("canary.json", planOf(nil, c))
	}
	r = reviewUpgrade(t, 2, "--old", old, "--new", next, "--plan", plan(id))
	expect(t, r.Planned, "planned-move none cloudflare_dns_record x1")
	expect(t, &r.Inferred)
	expectUnsupported(t, &r, "other-type cloudflare_record x1 open0")
	if got := gaps(&r); len(got) != 0 || r.Coverage.Planned != 1 {
		t.Errorf("%v, %+v", got, r.Coverage)
	}
	// The plan of another state still proves nothing.
	r = reviewUpgrade(t, 3, "--old", old, "--new", next, "--plan", plan(other))
	if got := gaps(&r); !slices.Equal(got, []string{"old plan-other-state"}) || r.Coverage.Planned != 0 {
		t.Errorf("%v, %+v", got, r.Coverage)
	}
}

// Older releases wrote a scripted New Relic monitor with the type of simple
// ones. The ID of the new type has another form of the same UUID.
func TestUpgradeScriptedMonitors(t *testing.T) {
	const simple, script = "newrelic_synthetics_monitor", "newrelic_synthetics_script_monitor"
	uuid := func(number int) string { return fmt.Sprintf("%d0000000-0000-4000-8000-000000000000", number) }
	guid := func(number int) string {
		return base64.RawStdEncoding.EncodeToString([]byte("1234567|SYNTH|MONITOR|" + uuid(number)))
	}
	old := (&output{}).add(simple, "canary_ping", object{"id": uuid(1)}, "name").add(simple, "canary_script", object{"id": uuid(2)}, "name").folder(t)
	next := (&output{}).add(simple, "canary_ping", object{"id": uuid(1)}, "name").add(script, "canary_script", object{"id": guid(2)}, "name", "script").folder(t)
	r := reviewUpgrade(t, 3, "--old", old, "--new", next)
	expect(t, &r.Inferred, "changed-type replace "+simple+" "+script+" x1")
	expectUnsupported(t, &r, "other-type "+simple+" x1 open1")
	// The plan would delete the live monitor.
	r = reviewUpgrade(t, 2, "--old", old, "--new", next, "--plan", evidence{t, t.TempDir()}.write("canary.json", planOf(nil,
		kept(simple, "canary_ping", object{"id": uuid(1)}), change(simple+".canary_script", simple, "canary_script", object{"id": uuid(2)}, nil, "delete"),
		change(script+".canary_script", script, "canary_script", nil, object{}, "create"))))
	expect(t, r.Planned, "planned-destroy destroy "+simple+" still-imported x1", "planned-create create "+script+" x1")
	// Text that only looks like such an ID stays as it is.
	other := base64.RawStdEncoding.EncodeToString([]byte("1234567|APM|APPLICATION|" + uuid(2)))
	r = reviewUpgrade(t, 2, "--old", (&output{}).add(simple, "canary", object{"id": uuid(2)}).folder(t), "--new", (&output{}).add(script, "canary", object{"id": other}).folder(t))
	expect(t, &r.Inferred, "omitted destroy "+simple+" unknown x1", "new-object create "+script+" new x1")
}

// The services share the API of parameter and subnet groups, but the provider
// has a type for each.
func TestUpgradeGroupsOfAnotherDatabaseService(t *testing.T) {
	for old, next := range map[string]string{"aws_docdb_cluster_parameter_group": "aws_rds_cluster_parameter_group", "aws_neptune_subnet_group": "aws_db_subnet_group"} {
		group := func(typ, value string) string {
			return (&output{}).add(typ, "canary", object{"id": "canary", "arn": canaryARN}, `description = "`+value+`"`).folder(t)
		}
		r := reviewUpgrade(t, 3, "--old", group(old, "canary-a"), "--new", group(next, "canary-b"))
		expect(t, &r.Inferred, "changed-type replace "+old+" "+next+" x1")
		expectUnsupported(t, &r, "other-type "+old+" x1 open1")
	}
}
