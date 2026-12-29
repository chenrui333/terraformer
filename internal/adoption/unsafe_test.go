// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// These tests start from files, as a user has them, and share no helper with
// the tests of the individual rules. Each case changes one thing in a review
// that gives a block, and expects no block.

const (
	unsafeAccount = "123456789012"
	unsafeProof   = `"ownership":"account","evidence":["caller-account","stacks-inspected","tags-inspected"]`
	unsafeVPC     = `{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-0a1b2c3d4e5f60718",` + unsafeProof + `}]}`
	unsafeAWS     = `provider[\"registry.terraform.io/hashicorp/aws\"]`
)

// review is the input of one adopt command.
type review struct {
	region, collections string
	states              []string // The resources of each state.
	binds, targets      []string
	mapping             string
}

func (v review) run(t *testing.T) (Report, error) {
	t.Helper()
	dir := t.TempDir()
	save := func(name, data string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	paths := make([]string, len(v.states))
	for n, resources := range v.states {
		paths[n] = save(fmt.Sprint("state", n), fmt.Sprintf(`{"version":4,"serial":1,"lineage":"lineage-%d","outputs":{},"resources":[%s]}`, n+1, resources))
	}
	mapping := v.mapping
	if mapping != "" {
		mapping = save("mapping", mapping)
	}
	snapshot := save("inventory", fmt.Sprintf(`{"version":1,"provider":"aws","account":%q,"region":%q,"collections":[%s]}`, unsafeAccount, v.region, v.collections))
	return Compare(snapshot, paths, v.binds, v.targets, mapping)
}

// blocks lists the proposed blocks. A review that the command cannot read
// proves nothing about its rules, so an error fails the test.
func (v review) blocks(t *testing.T) []string {
	t.Helper()
	r, err := v.run(t)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []string
	for _, f := range r.Findings {
		if f.Block != "" {
			blocks = append(blocks, f.Block)
		}
	}
	return blocks
}

func object(kind, name, instance string) string {
	return fmt.Sprintf(`{"mode":"managed","type":%q,"name":%q,"provider":"%s","instances":[%s]}`, kind, name, unsafeAWS, instance)
}

// baseline is an object that one state can import, or move if it owns it.
type baseline struct {
	kind, id, row, parents string
	region                 string // us-east-1 if empty.
	moveOnly               bool
	attributes             string
}

func baselines() []baseline {
	const hex = "0a1b2c3d4e5f60718"
	row := func(id, rest string) string {
		return `{"id":"` + id + `",` + unsafeProof + rest + `}`
	}
	list := []baseline{
		{kind: "aws_vpc", id: "vpc-" + hex},
		{kind: "aws_subnet", id: "subnet-" + hex},
		{kind: "aws_security_group", id: "sg-" + hex, row: row("sg-"+hex, `,"name":"web"`)},
		{kind: "aws_iam_role", id: "deploy", region: "global", row: row("deploy", `,"config":{"path":"/team/"}`)},
		{kind: "aws_rds_cluster", id: "orders", moveOnly: true, row: row("orders", `,"config":{"engine":"aurora-mysql"}`)},
		{kind: "aws_nat_gateway", id: "nat-" + hex, parents: unsafeVPC,
			row: row("nat-"+hex, `,"config":{"availability_mode":"zonal","state":"available"},"links":[{"relation":"vpc","type":"aws_vpc","id":"vpc-`+hex+`","inferred":true}]`)},
		{kind: "aws_vpc_endpoint", id: "vpce-" + hex, row: row("vpce-"+hex, `,"config":{"service":"com.amazonaws.us-east-1.s3"}`)},
		{kind: "aws_lb", id: "arn:aws:elasticloadbalancing:us-east-1:" + unsafeAccount + ":loadbalancer/app/web/0a1b2c3d4e5f6071"},
		{kind: "aws_s3_bucket", id: "orders-archive"},
		{kind: "aws_eks_node_group", id: "prod:web"},
		{kind: "aws_rds_cluster_instance", id: "orders-1", attributes: `"id":"orders-1","identifier":"orders-1"`},
	}
	for n := range list {
		b := &list[n]
		if b.row == "" {
			b.row = row(b.id, "")
		}
		if b.region == "" {
			b.region = "us-east-1"
		}
		if b.attributes == "" {
			b.attributes = `"id":"` + b.id + `"`
		}
	}
	return list
}

func (b baseline) collections() string {
	c := `{"type":"` + b.kind + `","status":"complete","resources":[` + b.row + `]}`
	if b.parents != "" {
		c += "," + b.parents
	}
	return c
}

func (b baseline) review(states ...string) review {
	v := review{region: b.region, collections: b.collections(), states: states, targets: []string{"1:" + b.kind + ".new=" + b.id}}
	for n := range states {
		v.binds = append(v.binds, fmt.Sprintf("%d:aws:%s:%s", n+1, unsafeAccount, b.region))
	}
	return v
}

// other is a valid ID of another object.
func (b baseline) other() string { return b.id[:len(b.id)-1] + "2" }

func (b baseline) owner(name string) string {
	return object(b.kind, name, `{"attributes":{`+b.attributes+`}}`)
}

func TestUnsafeProposals(t *testing.T) {
	type change struct {
		name string
		edit func(b baseline, v *review)
		// The command can refuse the review for this reason, before it looks
		// at any rule. Every other review must be valid.
		refused string
	}
	replace := func(old, updated string) func(baseline, *review) {
		return func(b baseline, v *review) {
			// Change the object, not its parents.
			v.collections = strings.Replace(v.collections, old, updated, 1)
			if !strings.Contains(v.collections, updated) {
				t.Fatalf("%s: nothing to replace by %s", b.kind, updated)
			}
		}
	}
	add := func(state func(b baseline) string) func(baseline, *review) {
		return func(b baseline, v *review) {
			v.states[0] = strings.TrimPrefix(v.states[0]+","+state(b), ",")
		}
	}
	changes := []change{
		// Another manager.
		{"CloudFormation", replace(unsafeProof, `"ownership":"external","evidence":["cloudformation-stack-member"]`), ""},
		{"replaced by a running stack update", replace(unsafeProof, `"ownership":"unknown","evidence":["stack-operation-pending"]`), ""},
		{"controller link", func(b baseline, v *review) {
			const link = `"links":[{"relation":"managed-by","type":"aws_eks_addon","id":"prod:vpc-cni"}`
			if strings.Contains(b.row, `"links":[`) {
				replace(`"links":[`, link+`,`)(b, v)
			} else {
				replace(unsafeProof, unsafeProof+`,`+link+`]`)(b, v)
			}
		}, ""},
		{"later evidence code", replace(`"caller-account",`, `"caller-account","shared-with-a-service",`), ""},
		{"tags and stacks without an owner", replace(`"caller-account",`, ``), ""},
		// Another account.
		// The ARN of a load balancer names its owner, so the review contradicts itself.
		{"shared by another account", replace(unsafeProof, `"ownership":"external","owner_account":"210987654321","evidence":["foreign-account"]`), "invalid or ambiguous inventory identity"},
		{"foreign owner without its account", replace(unsafeProof, `"ownership":"external","evidence":["foreign-account"]`), "foreign-account evidence requires an explicit owner account"},
		{"claims to be owned here but names another account", replace(unsafeProof, unsafeProof+`,"owner_account":"210987654321"`), "invalid foreign inventory owner"},
		{"state bound to another account", func(b baseline, v *review) { v.binds[0] = "1:aws:210987654321:" + b.region }, "expected unique --bind"},
		{"state bound to another region", func(_ baseline, v *review) { v.binds[0] = "1:aws:" + unsafeAccount + ":eu-west-1" }, "expected unique --bind"},
		// The scan.
		{"incomplete scan", replace(`"status":"complete"`, `"status":"incomplete"`), ""},
		{"denied scan", replace(`"status":"complete"`, `"status":"denied"`), "unobserved inventory collection contains resources"},
		{"not in the snapshot", func(b baseline, v *review) { replace(b.id, b.other())(b, v) }, "target does not identify an inventory object"},
		// Terraform.
		{"two owners in one state", add(func(b baseline) string { return b.owner("one") + "," + b.owner("two") }), ""},
		{"deposed owner", add(func(b baseline) string {
			return object(b.kind, "one", `{"deposed":"0a1b2c3d","attributes":{`+b.attributes+`}}`)
		}), ""},
		{"active and deposed owner", add(func(b baseline) string {
			return object(b.kind, "one", `{"attributes":{`+b.attributes+`}},{"deposed":"0a1b2c3d","attributes":{`+b.attributes+`}}`)
		}), ""},
		{"tainted owner", add(func(b baseline) string {
			return object(b.kind, "one", `{"status":"tainted","attributes":{`+b.attributes+`}}`)
		}), ""},
		{"owner in another workspace", func(b baseline, v *review) {
			v.states = append(v.states, b.owner("elsewhere"))
			v.binds = append(v.binds, "2:aws:"+unsafeAccount+":"+b.region)
		}, ""},
		{"import into two workspaces", func(b baseline, v *review) {
			v.states = append(v.states, "")
			v.binds = append(v.binds, "2:aws:"+unsafeAccount+":"+b.region)
			v.targets = append(v.targets, "2:"+b.kind+".new="+b.id)
		}, "duplicate identity or occupied target resource"},
		{"two addresses in one workspace", func(b baseline, v *review) { v.targets = append(v.targets, "1:"+b.kind+".other="+b.id) }, "duplicate identity or occupied target resource"},
		{"owner without a binding", func(b baseline, v *review) {
			v.states = append(v.states, b.owner("elsewhere"))
		}, "state 2: "},
		// The Cloud Control provider manages the same objects with its own types.
		{"awscc owner", add(func(b baseline) string {
			return `{"mode":"managed","type":"awscc_ec2_vpc","name":"one","provider":"provider[\"registry.terraform.io/hashicorp/awscc\"]","instances":[{"attributes":{"id":"` + strings.Replace(b.id, ":web", "|web", 1) + `"}}]}`
		}), ""},
		{"Cloud Control owner in another workspace", func(b baseline, v *review) {
			v.states = append(v.states, object("aws_cloudcontrolapi_resource", "one", `{"attributes":{"id":"`+b.id+`"}}`))
			v.binds = append(v.binds, "2:aws:"+unsafeAccount+":"+b.region)
		}, ""},
		// The destination.
		{"address in use", add(func(b baseline) string {
			return object(b.kind, "new", `{"attributes":{`+strings.ReplaceAll(b.attributes, b.id, strings.Replace(b.id, "0a1b", "ffff", 1))+`}}`)
		}), "duplicate identity or occupied target resource"},
		{"address with no instances", add(func(b baseline) string { return object(b.kind, "new", "") }), "duplicate identity or occupied target resource"},
		{"address of another type", func(b baseline, v *review) { v.targets[0] = "1:aws_kms_key.new=" + b.id }, "expected --target"},
		{"address in a quoted key with a template", func(b baseline, v *review) { v.targets[0] = `1:` + b.kind + `.new["${x}"]=` + b.id }, "expected --target"},
		{"another object at the address", func(b baseline, v *review) { v.targets[0] = "1:" + b.kind + ".new=" + b.other() }, "target does not identify an inventory object"},
	}
	for _, b := range baselines() {
		t.Run(b.kind, func(t *testing.T) {
			imported, moved := b.review("").blocks(t), b.review(b.owner("old")).blocks(t)
			if b.moveOnly != (len(imported) == 0) || len(imported) > 1 || len(moved) != 1 || !strings.HasPrefix(moved[0], "moved {") {
				t.Fatalf("the unchanged review gives %q and %q", imported, moved)
			}
			for _, c := range changes {
				// Also for an object that the state owns already.
				for _, state := range []string{"", b.owner("old")} {
					v := b.review(state)
					c.edit(b, &v)
					if _, err := v.run(t); err != nil {
						if c.refused == "" || !strings.Contains(err.Error(), c.refused) {
							t.Errorf("%s, owned %t: %v", c.name, state != "", err)
						}
						continue
					}
					if blocks := v.blocks(t); len(blocks) != 0 {
						t.Errorf("%s, owned %t: %q", c.name, state != "", blocks)
					}
				}
			}
		})
	}
}

// Every resource that could own the object counts, not only the last one.
func TestUnsafeControlClaims(t *testing.T) {
	b := baselines()[0]
	control := func(name string) string {
		return object("aws_cloudcontrolapi_resource", name, `{"attributes":{"id":"`+b.id+`"}}`)
	}
	v := b.review(control("one")+","+control("two"), control("three"))
	r, err := v.run(t)
	if err != nil {
		t.Fatal(err)
	}
	scanned := inventory.Snapshot{Account: unsafeAccount, Region: b.region, Collections: []inventory.Collection{{Type: b.kind}}}
	if got := r.UnresolvedClaims(scanned); got != 3 {
		t.Errorf("%d of 3 claims", got)
	}
	if blocks := v.blocks(t); len(blocks) != 0 {
		t.Errorf("%q", blocks)
	}
}

// Services create these objects and keep changing or deleting them. The API
// shows nothing but the name.
func TestUnsafeServiceNames(t *testing.T) {
	for _, tc := range []struct{ kind, id, name, region, config string }{
		{"aws_security_group", "sg-0a1b2c3d4e5f60718", "default", "us-east-1", "{}"},
		{"aws_security_group", "sg-0a1b2c3d4e5f60718", "k8s-elb-a0b1c2d3e4f5", "us-east-1", "{}"},
		{"aws_security_group", "sg-0a1b2c3d4e5f60718", "ElasticMapReduce-master", "us-east-1", "{}"},
		{"aws_security_group", "sg-0a1b2c3d4e5f60718", "ElasticMapReduce-ServiceAccess", "us-east-1", "{}"},
		{"aws_iam_role", "stacksets-exec-0123456789abcdef", "", "global", `{"path":"/"}`},
		{"aws_iam_role", "AWSServiceRoleForECS", "", "global", `{"path":"/"}`},
		{"aws_iam_role", "AWSReservedSSO_Admin_0123456789abcdef", "", "global", `{"path":"/"}`},
		{"aws_s3_bucket", "elasticbeanstalk-us-east-1-123456789012", "", "us-east-1", "{}"},
	} {
		row := fmt.Sprintf(`{"type":%q,"status":"complete","resources":[{"id":%q,"name":%q,%s,"config":%s}]}`, tc.kind, tc.id, tc.name, unsafeProof, tc.config)
		v := review{region: tc.region, collections: row, binds: []string{"1:aws:" + unsafeAccount + ":" + tc.region}, targets: []string{"1:" + tc.kind + ".new=" + tc.id}}
		for _, state := range []string{"", object(tc.kind, "old", `{"attributes":{"id":"`+tc.id+`"}}`)} {
			v.states = []string{state}
			if blocks := v.blocks(t); len(blocks) != 0 {
				t.Errorf("%s: %q", tc.name+tc.id, blocks)
			}
		}
	}
}

// Only the owner of a VPC can create these objects in it, so that VPC must be
// observed, not default and not shared by another account.
func TestUnsafeSharedNetwork(t *testing.T) {
	const own = `"ownership":"account","evidence":["caller-account","stacks-inspected","tags-inspected"]}]}`
	for name, parent := range map[string]string{
		"shared by another account": `{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-0a1b2c3d4e5f60718","ownership":"external","owner_account":"210987654321","evidence":["foreign-account"]}]}`,
		"default VPC":               `{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-0a1b2c3d4e5f60718","ownership":"external","evidence":["provider-managed"]}]}`,
		"another VPC":               `{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-ffffffffffffffff0",` + own,
		"incomplete list of VPCs":   `{"type":"aws_vpc","status":"incomplete","resources":[{"id":"vpc-0a1b2c3d4e5f60718",` + own,
		"no list of VPCs":           `{"type":"aws_subnet","status":"complete","resources":[]}`,
	} {
		for kind, row := range map[string]string{
			"aws_nat_gateway":                  `"id":"nat-0a1b2c3d4e5f60718","config":{"availability_mode":"zonal","state":"available"},"links":[{"relation":"vpc","type":"aws_vpc","id":"vpc-0a1b2c3d4e5f60718","inferred":true}]`,
			"aws_egress_only_internet_gateway": `"id":"eigw-0a1b2c3d4e5f60718","links":[{"relation":"vpc","type":"aws_vpc","id":"vpc-0a1b2c3d4e5f60718","inferred":true}]`,
			"aws_flow_log":                     `"id":"fl-0a1b2c3d4e5f60718","config":{"status":"ACTIVE"},"links":[{"relation":"vpc","type":"aws_vpc","id":"vpc-0a1b2c3d4e5f60718","inferred":true}]`,
		} {
			id := strings.Split(row, `"`)[3]
			unowned := `"ownership":"unknown","evidence":["` + inventory.OwnerUnverified + `","stacks-inspected","tags-inspected"]`
			v := review{region: "us-east-1", states: []string{""}, binds: []string{"1:aws:" + unsafeAccount + ":us-east-1"}, targets: []string{"1:" + kind + ".new=" + id}}
			v.collections = `{"type":"` + kind + `","status":"complete","resources":[{` + unowned + `,` + row + `}]},`
			safe := v
			safe.collections += unsafeVPC
			if len(safe.blocks(t)) != 1 {
				t.Fatalf("%s in an own VPC gives no block", kind)
			}
			v.collections += parent
			if blocks := v.blocks(t); len(blocks) != 0 {
				t.Errorf("%s, %s: %q", kind, name, blocks)
			}
		}
	}
}

// A partition has one bucket of a name. A state that has it in another account
// or region is either wrong about that or owns the observed bucket.
func TestUnsafeBucketName(t *testing.T) {
	const provider = `{"provider":"` + unsafeAWS + `",`
	b := baseline{kind: "aws_s3_bucket", id: "orders-archive", row: `{"id":"orders-archive",` + unsafeProof + `}`, region: "us-east-1"}
	for scope, blocks := range map[string]int{
		`"account":"123456789012","region":"us-west-2"`:  0,
		`"account":"210987654321","region":"eu-west-1"`:  0,
		`"account":"210987654321","region":"cn-north-1"`: 1, // Another partition.
	} {
		for name, want := range map[string]int{b.id: blocks, "other": 1} {
			v := b.review("", object(b.kind, "elsewhere", `{"attributes":{"id":"`+name+`"}}`))
			v.binds = nil
			v.mapping = `{"version":1,"workspaces":[
				{"state":1,"workspace":"app","lineage":"lineage-1","providers":[` + provider + `"account":"123456789012","region":"us-east-1"}]},
				{"state":2,"workspace":"other","lineage":"lineage-2","providers":[` + provider + scope + `}]}]}`
			r, err := v.run(t)
			if err != nil {
				t.Fatal(err)
			}
			if got := v.blocks(t); len(got) != want {
				t.Errorf("%s with %s: %q", name, scope, got)
			}
			if name == "other" && r.UnresolvedClaims(inventory.Snapshot{Account: unsafeAccount, Region: "us-east-1", Collections: []inventory.Collection{{Type: b.kind}}}) != 0 {
				t.Errorf("%s: an unrelated bucket is in doubt", scope)
			}
		}
	}
}
