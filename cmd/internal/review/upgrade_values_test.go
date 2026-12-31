// SPDX-License-Identifier: Apache-2.0

package review

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/upgrade"
)

func expectUnsupported(t *testing.T, r *upgrade.Report, want ...string) {
	t.Helper()
	got := []string{}
	for _, c := range r.Unsupported {
		if c.Meaning == "" || c.Action == "" || c.Number == 0 {
			got = append(got, "incomplete comparison "+c.Code)
		}
		got = append(got, strings.Join(strings.Fields(fmt.Sprintf("%s %s %s x%d open%d", c.Code, c.Type, cmp.Or(c.Path, c.Argument), c.Resources, c.WithoutPlan)), " "))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("unsupported: got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

const instanceID = "i-0123456789abcdef0"

func instance(arguments ...string) *output {
	return (&output{}).add("aws_instance", "canary", object{"id": instanceID}, arguments...)
}

// Each comparison of values: a change, no change, and a difference that files
// alone cannot judge.
func TestUpgradeValues(t *testing.T) {
	disk := func(size, more string) string {
		return "ebs_block_device {\n device_name = \"canary-" + size + "\"\n volume_size = " + size + "\n" + more + " }"
	}
	for name, tc := range map[string]struct {
		old, next   []string
		exit        int
		findings    []string
		unsupported []string
	}{
		"text":           {old: []string{`ami = "canary-a"`}, next: []string{`ami = "canary-b"`}, exit: 2, findings: []string{"changed-value unknown aws_instance ami x1"}},
		"equal text":     {old: []string{`ami = "canary-\u003e"`}, next: []string{`ami = "canary->"`}},
		"number as text": {old: []string{`hibernation = "true"`, `cpu_core_count = "2"`}, next: []string{`hibernation = true`, `cpu_core_count = 2`}},
		"null":           {old: []string{`ami = null`}, next: nil},
		"template text":  {old: []string{`ami = "$${canary}"`}, next: []string{`ami = "$${canary}"`}},
		"text that an import escapes": { // It starts with "<<", which is not a heredoc.
			old: []string{`user_data = "%{if true}\u003c\u003c%{endif}canary-a"`}, next: []string{`user_data = "%{if true}<<%{endif}canary-b"`}, exit: 2, findings: []string{"changed-value unknown aws_instance user_data x1"},
		},
		"same text that an import escapes": {old: []string{`user_data = "%{if true}\u003c\u003c%{endif}canary"`}, next: []string{`user_data = "%{if true}<<%{endif}canary"`}},
		"argument of one block": {
			old: []string{"root_block_device {\n volume_size = 8\n iops = 1\n }"}, next: []string{"root_block_device {\n volume_size = 9\n throughput = 1\n }"}, exit: 2,
			findings: []string{"changed-value unknown aws_instance root_block_device.volume_size x1", "argument-removed unknown aws_instance root_block_device.iops x1",
				"argument-added unknown aws_instance root_block_device.throughput x1"},
		},
		"blocks in another order": {old: []string{disk("1", ""), disk("2", "")}, next: []string{disk("2", ""), disk("1", "")}, exit: 3, unsupported: []string{"form-only aws_instance ebs_block_device x1 open1"}},
		"one of several blocks":   {old: []string{disk("1", ""), disk("2", "")}, next: []string{disk("1", ""), disk("3", "")}, exit: 2, findings: []string{"changed-value unknown aws_instance ebs_block_device x1"}},
		"another block":           {old: []string{disk("1", "")}, next: []string{disk("1", ""), disk("2", "")}, exit: 2, findings: []string{"changed-value unknown aws_instance ebs_block_device x1"}},
		"list in another order": {
			old: []string{`security_groups = ["canary-a", "canary-b"]`}, next: []string{"security_groups = [\n  \"canary-b\",\n  \"canary-a\",\n]"}, exit: 3,
			unsupported: []string{"form-only aws_instance security_groups x1 open1"},
		},
		"another list":  {old: []string{`security_groups = ["canary-a", "canary-b"]`}, next: []string{`security_groups = ["canary-a"]`}, exit: 2, findings: []string{"changed-value unknown aws_instance security_groups x1"}},
		"repeated item": {old: []string{`security_groups = ["canary-a", "canary-a"]`}, next: []string{`security_groups = ["canary-a"]`}, exit: 2, findings: []string{"changed-value unknown aws_instance security_groups x1"}},
		"value of a map": { // The key can be private.
			old: []string{`tags = { canary_key = "a", other = "b" }`}, next: []string{"tags = {\n other = \"b\"\n \"canary_key\" = \"c\"\n}"}, exit: 2, findings: []string{"changed-value unknown aws_instance tags x1"},
		},
		"map in another order": {old: []string{`tags = { canary_key = "a", other = "b" }`}, next: []string{"tags = {\n other = \"b\"\n \"canary_key\" : \"a\"\n}"}},
		"type inside of a map": {old: []string{`tags = { canary = 1 }`}, next: []string{`tags = { canary = "1" }`}, exit: 3, unsupported: []string{"form-only aws_instance tags x1 open1"}},
		"form of JSON": {
			old: []string{"user_data = <<EOT\n{\n  \"canary\": [1, 2],\n  \"a\": true\n}\nEOT"}, next: []string{`user_data = "{\"a\":true,\"canary\":[1,2]}"`}, exit: 3,
			unsupported: []string{"form-only aws_instance user_data x1 open1"},
		},
		"other JSON": {
			old: []string{"user_data = <<EOT\n{\n  \"canary\": [1, 2]\n}\nEOT"}, next: []string{`user_data = "{\"canary\":[2,1]}"`}, exit: 2,
			findings: []string{"changed-value unknown aws_instance user_data x1"},
		},
		"same variable in a list": {old: []string{`security_groups = [var.canary]`}, next: []string{`security_groups = [var.canary]`}, exit: 3, unsupported: []string{"expression aws_instance security_groups x1 open1"}},
		"function in a block": {
			old: []string{"root_block_device {\n volume_size = file(\"canary\")\n }"}, next: []string{"root_block_device {\n volume_size = file(\"canary\")\n }"}, exit: 3,
			unsupported: []string{"expression aws_instance root_block_device.volume_size x1 open1"},
		},
		"nested dynamic block": {
			old:  []string{disk("1", "dynamic \"settings\" {\n for_each = var.canary\n content {\n }\n }\n")},
			next: []string{disk("1", "dynamic \"settings\" {\n for_each = var.canary\n content {\n }\n }\n")}, exit: 3,
			unsupported: []string{"expression aws_instance ebs_block_device.settings x1 open1"},
		},
		"same output of another folder": {old: []string{`subnet_id = data.terraform_remote_state.canary.outputs.canary_a`}, next: []string{`subnet_id = "${data.terraform_remote_state.canary.outputs.canary_a}"`}},
		"other output of another folder": {
			old: []string{`subnet_id = data.terraform_remote_state.canary.outputs.canary_a`}, next: []string{`subnet_id = data.terraform_remote_state.canary.outputs.canary_b`}, exit: 3,
			unsupported: []string{"expression aws_instance subnet_id x1 open1"},
		},
		"reference to itself": {old: []string{`host_id = "` + instanceID + `"`}, next: []string{`host_id = aws_instance.canary.id`}},
		"reference in a list": {old: []string{`security_groups = ["` + instanceID + `"]`}, next: []string{`security_groups = ["${aws_instance.canary.id}"]`}},
		"reference to another ID": {
			old: []string{`host_id = "canary"`}, next: []string{`host_id = aws_instance.canary.id`}, exit: 2, findings: []string{"changed-value unknown aws_instance host_id x1"},
		},
		"ignored argument": {old: []string{`ami = "canary-a"`}, next: []string{`ami = "canary-b"`, "lifecycle {\n ignore_changes = [ami]\n }"}},
		"everything ignored": {
			old: []string{"root_block_device {\n volume_size = 8\n }"}, next: []string{"root_block_device {\n volume_size = 9\n }", "lifecycle {\n ignore_changes = all\n }"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			for i, folders := range [][2][]string{{tc.old, tc.next}, {tc.next, tc.old}} {
				if i == 1 && (strings.Contains(name, "ignored") || slices.ContainsFunc(tc.findings, func(f string) bool { return strings.HasPrefix(f, "argument-") })) {
					continue // not the same in the other direction
				}
				r := reviewUpgrade(t, tc.exit, "--old", instance(folders[0]...).folder(t), "--new", instance(folders[1]...).folder(t))
				expect(t, &r.Inferred, slices.Clone(tc.findings)...)
				expectUnsupported(t, &r, slices.Clone(tc.unsupported)...)
			}
		})
	}
}

// A changed credential is not a finding, so that nobody learns more than that.
func TestUpgradeCredentialValues(t *testing.T) {
	database := func(password string) string {
		return (&output{}).add("aws_db_instance", "canary", object{"id": "canary"}, `password = "`+password+`"`, `engine = "canary"`).folder(t)
	}
	r := reviewUpgrade(t, 3, "--old", database("canary-a"), "--new", database("canary-b"))
	expect(t, &r.Inferred)
	expectUnsupported(t, &r, "credential-value aws_db_instance password x1 open1")
	r = reviewUpgrade(t, 0, "--old", database("canary-a"), "--new", database("canary-a"))
	expectUnsupported(t, &r)
}

// A plan answers what files cannot.
func TestUpgradePlanAnswersComparisons(t *testing.T) {
	e := evidence{t, t.TempDir()}
	old, next := instance(`security_groups = ["canary-a", "canary-b"]`), instance(`security_groups = ["canary-b", "canary-a"]`)
	plan := e.write("canary.json", planOf(nil, kept("aws_instance", "canary", object{"id": instanceID})))
	r := reviewUpgrade(t, 0, "--old", old.folder(t), "--new", next.folder(t), "--plan", plan)
	expectUnsupported(t, &r, "form-only aws_instance security_groups x1 open0")
	if want := (upgrade.Coverage{Resources: 1, Planned: 1}); r.Coverage != want {
		t.Errorf("coverage %+v", r.Coverage)
	}
	// A plan of another folder does not.
	folders := func(o *output) string { return tree(t, map[string]*output{"a": o, "b": vpc("canary", 0)}) }
	r = reviewUpgrade(t, 3, "--old", folders(old), "--new", folders(next), "--plan", e.write("canary-b.json", planOf(nil, keptVPC("canary", 0))))
	expectUnsupported(t, &r, "form-only aws_instance security_groups x1 open1")
	if want := (upgrade.Coverage{Resources: 2, Planned: 1}); r.Coverage != want {
		t.Errorf("coverage %+v", r.Coverage)
	}
	for _, g := range r.Evidence {
		if want := []upgrade.TypeCount{{Type: "aws_instance", Resources: 1}}; !slices.Equal(g.Types, want) {
			t.Errorf("%s: types %+v", g.Code, g.Types)
		}
	}
	// Static findings say how many of their resources no plan covers.
	changed := instance(`ami = "canary-a"`)
	r = reviewUpgrade(t, 2, "--old", changed.folder(t), "--new", instance(`ami = "canary-b"`).folder(t), "--plan", plan)
	if f := r.Inferred.Findings; len(f) != 1 || f[0].WithoutPlan != 0 {
		t.Errorf("%+v", f)
	}
	r = reviewUpgrade(t, 2, "--old", changed.folder(t), "--new", instance(`ami = "canary-b"`).folder(t))
	if f := r.Inferred.Findings; len(f) != 1 || f[0].WithoutPlan != 1 {
		t.Errorf("%+v", f)
	}
}

func TestUpgradeValuesInJSON(t *testing.T) {
	folder := func(arguments string) string {
		o := instance()
		root := o.folder(t)
		dir := filepath.Join(root, "canary", "service")
		if err := os.Remove(filepath.Join(dir, "resources.tf")); err != nil {
			t.Fatal(err)
		}
		o.write("resources.tf.json", `{"resource":{"aws_instance":{"canary":{`+arguments+`}}}}`)
		o.write(".terraformer-manifest.json", object{"version": 1, "sha256": object{"resources.tf.json": "canary"}})
		return root
	}
	for name, tc := range map[string]struct {
		old, next   string
		exit        int
		findings    []string
		unsupported []string
	}{
		"equal":      {`"ami":"canary","root_block_device":[{"volume_size":8}]`, `"root_block_device":[{"volume_size":8}],"ami":"canary"`, 0, nil, nil},
		"reference":  {`"host_id":"` + instanceID + `"`, `"host_id":"${aws_instance.canary.id}"`, 0, nil, nil},
		"changed":    {`"ami":"canary-a","root_block_device":[{"volume_size":8}]`, `"ami":"canary-b","root_block_device":[{"volume_size":9}]`, 2, []string{"changed-value unknown aws_instance ami x1", "changed-value unknown aws_instance root_block_device x1"}, nil},
		"other form": {`"root_block_device":[{"volume_size":8}]`, `"root_block_device":[{"volume_size":"8"}]`, 3, nil, []string{"form-only aws_instance root_block_device x1 open1"}},
		"template":   {`"security_groups":["a-${var.canary}"]`, `"security_groups":["a-${var.canary}"]`, 3, nil, []string{"expression aws_instance security_groups x1 open1"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := reviewUpgrade(t, tc.exit, "--old", folder(tc.old), "--new", folder(tc.next))
			expect(t, &r.Inferred, tc.findings...)
			expectUnsupported(t, &r, tc.unsupported...)
		})
	}
	r := reviewUpgrade(t, 3, "--old", instance(`ami = "canary"`).folder(t), "--new", folder(`"ami":"canary"`))
	expect(t, &r.Inferred)
	expectUnsupported(t, &r, "other-syntax aws_instance x1 open1")
}

func TestUpgradeProviders(t *testing.T) {
	const aws = `provider["registry.terraform.io/hashicorp/aws"]`
	build := func(state, requirement, alias string) string {
		o := &output{}
		if requirement != "" {
			fmt.Fprintf(&o.config, "terraform {\n  required_providers {\n    aws = {\n      source = %q\n    }\n  }\n}\n", requirement)
		}
		if alias != "" {
			o.add("aws_vpc", "canary", object{"id": "vpc-0123456789abcdef0"}, "provider = "+alias)
		} else {
			o.add("aws_vpc", "canary", object{"id": "vpc-0123456789abcdef0"})
		}
		o.resources[0]["provider"] = state
		return o.folder(t)
	}
	old := build(aws, "", "")
	for name, tc := range map[string]struct {
		old, next   string
		exit        int
		findings    []string
		unsupported []string
	}{
		"same":                    {old, build(aws, "hashicorp/aws", ""), 0, nil, nil},
		"state of OpenTofu":       {old, build(`provider["registry.opentofu.org/hashicorp/aws"]`, "", ""), 0, nil, nil},
		"other source":            {old, build(aws, "canary/aws", ""), 2, []string{"changed-provider-source unknown aws_vpc x1"}, nil},
		"other source in state":   {old, build(`provider["canary.example/canary/aws"]`, "", ""), 2, []string{"changed-provider-source unknown aws_vpc x1"}, nil},
		"alias":                   {old, build(aws, "", "aws.canary"), 2, []string{"changed-provider-alias unknown aws_vpc x1"}, nil},
		"same alias":              {build(aws+".canary", "", ""), build(aws, "", "aws.canary"), 0, nil, nil},
		"other alias":             {build(aws+".canary", "", ""), build(aws, "", "aws.canary_b"), 2, []string{"changed-provider-alias unknown aws_vpc x1"}, nil},
		"no alias any more":       {build(aws+".canary", "", ""), build(aws, "", ""), 2, []string{"changed-provider-alias unknown aws_vpc x1"}, nil},
		"state of Terraform 0.12": {build("provider.aws", "", ""), build(aws, "", ""), 3, nil, []string{"provider-unclear aws_vpc x1 open1"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := reviewUpgrade(t, tc.exit, "--old", tc.old, "--new", tc.next)
			expect(t, &r.Inferred, tc.findings...)
			expectUnsupported(t, &r, tc.unsupported...)
		})
	}
	// Two files that disagree about the source decide nothing.
	next := (&output{}).add("aws_vpc", "canary", object{"id": "vpc-0123456789abcdef0"})
	next.resources[0]["provider"] = aws
	for _, source := range []string{"hashicorp/aws", "canary/aws"} {
		fmt.Fprintf(&next.config, "terraform {\n  required_providers {\n    aws = {\n      source = %q\n    }\n  }\n}\n", source)
	}
	r := reviewUpgrade(t, 3, "--old", old, "--new", next.folder(t))
	expectUnsupported(t, &r, "provider-unclear aws_vpc x1 open1")
}

func TestUpgradeMoves(t *testing.T) {
	const id = "vpc-0123456789abcde00"
	moved := func(blocks ...string) string {
		text := ""
		for _, b := range blocks {
			from, to, _ := strings.Cut(b, " ")
			text += fmt.Sprintf("moved {\n  from = %s\n  to = %s\n}\n", from, to)
		}
		return text
	}
	run := func(exit int, old, next *output, blocks string) upgrade.Report {
		next.config.WriteString(blocks)
		return reviewUpgrade(t, exit, "--old", old.folder(t), "--new", next.folder(t))
	}
	// Blocks can follow each other.
	r := run(0, vpc("canary_a", 0), vpc("canary_c", 0), moved("aws_vpc.canary_a aws_vpc.canary_b", "aws_vpc.canary_b aws_vpc.canary_c"))
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
	r = run(2, vpc("canary_a", 0), vpc("canary_c", 0), moved("aws_vpc.canary_a aws_vpc.canary_b"))
	expect(t, &r.Inferred, "changed-address replace aws_vpc x1")
	r = run(3, vpc("canary_a", 0), vpc("canary_c", 0), moved("aws_vpc.canary_a aws_vpc.canary_b", "aws_vpc.canary_b aws_vpc.canary_a"))
	expect(t, &r.Inferred)
	expectUnsupported(t, &r, "unclear-move aws_vpc x1 open1")
	// A block for the resource covers each instance.
	each := func(name string) *output {
		o := vpc(name, 0)
		o.resources[0]["instances"] = []object{{"index_key": "canary.[\"x\"]", "attributes": object{"id": id}}}
		return o
	}
	r = run(0, each("canary_a"), each("canary_b"), moved("aws_vpc.canary_a aws_vpc.canary_b"))
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
	// The blocks of a module are elsewhere, so only state shows its resources.
	modules := func(old, next, blocks string) upgrade.Report {
		before, after := vpc("canary", 0).add("aws_eip", "canary", object{"id": "eipalloc-0123456789abcdef0"}), vpc("canary", 0).add("aws_eip", "canary", object{"id": "eipalloc-0123456789abcdef0"})
		for o, module := range map[*output]string{before: old, after: next} {
			if module != "" {
				o.resources[0]["module"] = module
				o.config.Reset()
				o.config.WriteString("resource \"aws_eip\" \"canary\" {\n}\n")
			}
		}
		return run(3, before, after, blocks)
	}
	r = modules("module.canary_a", "module.canary_b", "")
	expect(t, &r.Inferred, "changed-address replace aws_vpc module x1")
	r = modules("module.canary_a", "", "")
	expect(t, &r.Inferred, "changed-address replace aws_vpc module x1")
	r = modules(`module.canary_a["canary"].module.canary_c`, `module.canary_b[0].module.canary_c`, "")
	expect(t, &r.Inferred, "changed-address replace aws_vpc module x1")
	for _, tc := range [][3]string{
		{"module.canary_a", "module.canary_b", "module.canary_a module.canary_b"},
		{"module.canary_a.module.canary_c", "module.canary_b.module.canary_c", "module.canary_a module.canary_b"},
		{"module.canary_a", "", "module.canary_a.aws_vpc.canary aws_vpc.canary"},
	} {
		r = modules(tc[0], tc[1], moved(tc[2]))
		if expect(t, &r.Inferred); r.Declared != 1 {
			t.Errorf("%s: declared %d", tc[2], r.Declared)
		}
	}
	// Another object can take the old address after a declared move.
	both := vpc("canary_b", 0).add("aws_vpc", "canary_a", object{"id": "vpc-0123456789abcde01"}, "cidr_block")
	r = run(2, vpc("canary_a", 0), both, moved("aws_vpc.canary_a aws_vpc.canary_b"))
	expect(t, &r.Inferred, "new-object create aws_vpc new x1")
	// Without the new state, only the block says where the object is.
	old, next := tree(t, map[string]*output{"a": vpc("canary_a", 0)}), vpc("canary_b", 0)
	next.config.WriteString(moved("aws_vpc.canary_a aws_vpc.canary_b"))
	after := tree(t, map[string]*output{"a": next})
	apart(t, after, "a")
	r = reviewUpgrade(t, 3, "--old", old, "--new", after)
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
	apart(t, old, "a")
	r = reviewUpgrade(t, 3, "--old", old, "--new", after)
	if expect(t, &r.Inferred); r.Declared != 1 {
		t.Errorf("declared %d", r.Declared)
	}
}

func TestUpgradeIDs(t *testing.T) {
	const arn = "arn:aws:sns:us-east-1:111111111111:canary"
	topic := func(name, id, arn string) *output {
		return (&output{}).add("aws_sns_topic", name, object{"id": id, "arn": arn}, "name")
	}
	r := reviewUpgrade(t, 2, "--old", topic("canary", "canary-old", arn).folder(t), "--new", topic("canary", arn, arn).folder(t))
	expect(t, &r.Inferred, "changed-id unknown aws_sns_topic x1")
	// Another ARN is another object.
	r = reviewUpgrade(t, 2, "--old", topic("canary", "canary-old", arn).folder(t), "--new", topic("canary", "canary-new", arn+"-b").folder(t))
	expect(t, &r.Inferred, "address-collision replace aws_sns_topic x1")
	// Two resources with one ARN: nothing says which of them it was.
	r = reviewUpgrade(t, 2, "--old", topic("canary", "canary-old", arn).folder(t),
		"--new", topic("canary_a", "canary-a", arn).add("aws_sns_topic", "canary_b", object{"id": "canary-b", "arn": arn}, "name").folder(t))
	expect(t, &r.Inferred, "omitted destroy aws_sns_topic unknown x1", "new-object create aws_sns_topic new x2")
}

func TestUpgradeImportIDs(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	record := func(id, block string) *output {
		o := (&output{}).add("cloudflare_dns_record", "canary", object{"id": id})
		if block != "" {
			fmt.Fprintf(&o.config, "import {\n  to = cloudflare_dns_record.canary\n  id = %s\n}\n", block)
		}
		return o
	}
	const other = "0123456789abcdef0123456789abcdee"
	for name, tc := range map[string]struct {
		old, next   *output
		exit        int
		findings    []string
		unsupported []string
	}{
		"same":           {record(id, `"canary/`+id+`"`), record(id, `"canary/`+id+`"`), 0, nil, nil},
		"other form":     {record(id, `"`+id+`"`), record(id, `"canary/`+id+`"`), 2, []string{"changed-import-id none cloudflare_dns_record same-object new x1"}, nil},
		"other object":   {record(id, `"`+id+`"`), record(other, `"`+other+`"`), 2, []string{"changed-import-id unknown cloudflare_dns_record other-object new x1", "address-collision replace cloudflare_dns_record x1"}, nil},
		"only one block": {record(id, ""), record(id, `"`+id+`"`), 0, nil, nil},
		"not in state":   {record(id, ""), record(id, `"canary"`), 3, nil, []string{"import-id-form cloudflare_dns_record x1 open1"}},
		"variable":       {record(id, `"`+id+`"`), record(id, `var.canary`), 0, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := reviewUpgrade(t, tc.exit, "--old", copyOf(t, tc.old), "--new", copyOf(t, tc.next))
			expect(t, &r.Inferred, tc.findings...)
			expectUnsupported(t, &r, tc.unsupported...)
		})
	}
	// Without the new state, nobody can tell what the other ID means.
	old, next := tree(t, map[string]*output{"a": record(id, `"`+id+`"`)}), tree(t, map[string]*output{"a": record(id, `"canary/`+id+`"`)})
	apart(t, next, "a")
	r := reviewUpgrade(t, 3, "--old", old, "--new", next)
	expect(t, &r.Inferred, "changed-import-id unknown cloudflare_dns_record new x1")
}

func TestUpgradeSeveralOwners(t *testing.T) {
	twice := func(more object) *output {
		return vpc("canary", 0).add("aws_vpc", "canary_b", more, "cidr_block")
	}
	const id = "vpc-0123456789abcde00"
	r := reviewUpgrade(t, 2, "--old", twice(object{"id": id}).folder(t), "--new", vpc("canary", 0).folder(t))
	expect(t, &r.Inferred, "duplicate-owner destroy aws_vpc x2", "several-owners destroy aws_vpc new x1")
	// Other attributes: nothing proves that both are one object.
	r = reviewUpgrade(t, 3, "--old", twice(object{"id": id, "tags": object{"canary": "canary"}}).folder(t), "--new", vpc("canary", 0).folder(t))
	expect(t, &r.Inferred, "repeated-identity unknown aws_vpc x2")
	if got := gaps(&r); !slices.Equal(got, []string{"new ambiguous-identity"}) {
		t.Error(got)
	}
	// Both sides have two objects.
	r = reviewUpgrade(t, 0, "--old", twice(object{"id": "vpc-0123456789abcde01"}).folder(t), "--new", twice(object{"id": "vpc-0123456789abcde01"}).folder(t))
	expect(t, &r.Inferred)
	// A plan of one state does not show the owner in another one.
	const arn = "arn:aws:sns:us-east-1:111111111111:canary"
	topic := func() *output {
		return (&output{}).add("aws_sns_topic", "canary", object{"id": arn, "arn": arn}, "name")
	}
	r = reviewUpgrade(t, 2, "--old", tree(t, map[string]*output{"a": topic(), "b": topic()}), "--new", tree(t, map[string]*output{"a": topic()}))
	expect(t, &r.Inferred, "duplicate-owner destroy aws_sns_topic x2", "several-owners destroy aws_sns_topic other-state new x1")
}

// A type with another name is the same type. State proves that the object is the
// same, too.
func TestUpgradeRenamedTypes(t *testing.T) {
	claim := func(typ, name string) *output {
		return (&output{}).add(typ, name, object{"id": "canary/claim"}, "metadata")
	}
	const old, next = "kubernetes_config_map", "kubernetes_config_map_v1"
	r := reviewUpgrade(t, 2, "--old", claim(old, "canary").folder(t), "--new", claim(next, "canary").folder(t))
	expect(t, &r.Inferred, "changed-type replace "+old+" "+next+" renamed x1")
	r = reviewUpgrade(t, 2, "--old", claim(old, "canary").folder(t), "--new", (&output{}).add("kubernetes_service_v1", "canary", object{"id": "canary/claim"}, "metadata").folder(t))
	expect(t, &r.Inferred, "omitted destroy "+old+" unknown x1", "new-object create kubernetes_service_v1 new x1")
	// Without state, only the name is left.
	stateless := func(o *output) string {
		root := tree(t, map[string]*output{"a": o})
		apart(t, root, "a")
		return root
	}
	r = reviewUpgrade(t, 3, "--old", stateless(claim(old, "canary")), "--new", stateless(claim(next, "canary")))
	expect(t, &r.Inferred, "changed-type unknown "+old+" "+next+" same-name x1")
	r = reviewUpgrade(t, 3, "--old", stateless(claim(old, "canary")), "--new", stateless(claim(next, "canary_b")))
	expect(t, &r.Inferred, "address-missing unknown "+old+" x1", "new-address unknown "+next+" new x1")
	both := claim(next, "canary").add("kubernetes_config_map_v2", "canary", object{"id": "canary/claim"}, "metadata")
	r = reviewUpgrade(t, 3, "--old", stateless(claim(old, "canary")), "--new", stateless(both))
	expect(t, &r.Inferred, "address-missing unknown "+old+" x1", "new-address unknown "+next+" new x1", "new-address unknown kubernetes_config_map_v2 new x1")
}

// The addresses behind missing evidence are in the private report.
func TestUpgradeAmbiguousMatches(t *testing.T) {
	rule := func(names ...string) *output {
		o := &output{}
		for i, name := range names {
			o.add("vultr_firewall_rule", name, object{"id": "1", "firewall_group_id": fmt.Sprint("canary", i)}, "port")
		}
		return o
	}
	private := filepath.Join(t.TempDir(), "canary.json")
	before, after := rule("canary_a", "canary_b").folder(t), rule("canary_a").folder(t)
	r := reviewUpgrade(t, 3, "--old", before, "--new", after)
	i := slices.IndexFunc(r.Evidence, func(g upgrade.Gap) bool { return g.Code == "ambiguous-identity" })
	if i < 0 || !slices.Equal(r.Evidence[i].Types, []upgrade.TypeCount{{Type: "vultr_firewall_rule", Resources: 1}}) {
		t.Errorf("%+v", r.Evidence)
	}
	run(t, 0, "upgrade-review", "--old", before, "--new", after, "--private-report", private)
	data, err := os.ReadFile(private)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"gaps":[{"side":"new","code":"ambiguous-identity","resources":[{"folder":"canary/service","old":"vultr_firewall_rule.canary_b"}]}]`; !strings.Contains(string(data), want) {
		t.Errorf("%s", data)
	}
}
