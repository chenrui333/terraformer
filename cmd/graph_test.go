// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// The command's JSON contract, decoded separately from the compact report.
type graphOutput struct {
	Coverage       map[string]string         `json:"coverage"`
	Nodes          []relationships.Node      `json:"nodes"`
	Edges          []relationships.Reference `json:"edges"`
	MigrationOrder []relationships.Group     `json:"migration_order"`
	Path           []string                  `json:"path"`
}

func TestGraphCommand(t *testing.T) {
	dir := t.TempDir()
	input := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return "--inventory=" + path
	}
	a := input("a.json", `{"version":1,"provider":"aws","account":"111111111111","region":"us-west-2","collections":[
 {"type":"aws_subnet","status":"complete","resources":[{"id":"sub/1","ownership":"account","dependencies":["shared"],"config":{"private":"canary"}}]},
 {"type":"aws_vpc","status":"incomplete","resources":[{"id":"shared","ownership":"external"}]},
 {"type":"aws_security_group","status":"complete","resources":[{"id":"sg","ownership":"unknown","links":[
 {"type":"aws_vpc","id":"shared","relation":"vpc"},{"type":"aws_vpc","id":"shared","relation":"also"},
 {"type":"aws_vpc","account":"222222222222","id":"shared","relation":"peer"},
 {"type":"aws_vpc","region":"us-east-1","id":"shared","relation":"missing\"\n","inferred":true}]}]}]}`)
	b := input("b.json", `{"version":1,"provider":"aws","account":"222222222222","region":"us-west-2","collections":[{"type":"aws_vpc","status":"complete","resources":[{"id":"shared","ownership":"account"}]},{"type":"aws_subnet","status":"denied","resources":[]}]}`)
	execute := func(wantErr bool, args ...string) string {
		t.Helper()
		root := NewCmdRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(append([]string{"graph"}, args...))
		err := root.Execute()
		if (err != nil) != wantErr || strings.Contains(out.String(), "canary") || err != nil && (out.Len() != 0 || strings.Contains(err.Error(), "canary")) {
			t.Fatalf("error=%v output=%s", err, out.String())
		}
		return out.String()
	}
	raw := execute(false, a, b)
	if raw != execute(false, b, a) {
		t.Fatal("input order affected JSON")
	}
	var report graphOutput
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	const shared = "aws/111111111111/us-west-2/aws_vpc/shared"
	if report.Coverage["aws/222222222222/us-west-2/aws_subnet"] != "denied" || report.Coverage["aws/111111111111/us-west-2/aws_vpc"] != "incomplete" || len(report.Nodes) != 5 || len(report.MigrationOrder) != 4 {
		t.Fatal(raw)
	}
	if !slices.Contains(report.Nodes, relationships.Node{Key: shared, Ownership: "external", Dependents: 2}) || !slices.Contains(report.Nodes, relationships.Node{Key: "aws/111111111111/us-east-1/aws_vpc/shared", Unresolved: true, Dependents: 1}) {
		t.Fatal(raw)
	}
	if !slices.Contains(report.Edges, relationships.Reference{From: "aws/111111111111/us-west-2/aws_security_group/sg", To: "aws/222222222222/us-west-2/aws_vpc/shared", Relation: "peer", CrossAccount: true}) {
		t.Fatal(raw)
	}
	forward := execute(false, a, b, "--root=aws/111111111111/us-west-2/aws_subnet/sub%2F1")
	if !strings.Contains(forward, `"inferred":true`) || !strings.Contains(forward, `"dependents":2`) || strings.Contains(forward, "/sg\"") {
		t.Fatal(forward)
	}
	reverse := execute(false, a, b, "--root="+shared, "--reverse")
	if !strings.Contains(reverse, "/sg\"") || !strings.Contains(reverse, "sub%2F1") || strings.Contains(reverse, "peer") {
		t.Fatal(reverse)
	}
	dot := execute(false, a, b, "--format=dot")
	if dot != execute(false, b, a, "--format=dot") || !strings.Contains(dot, `missing\"\n (inferred)`) || !strings.Contains(dot, "cross-account") || !strings.Contains(dot, "unresolved") {
		t.Fatal(dot)
	}
	const sg = "aws/111111111111/us-west-2/aws_security_group/sg"
	const peer = "aws/222222222222/us-west-2/aws_vpc/shared"
	for _, format := range []string{"json", "dot", "mermaid"} {
		path := func(first, second string) string {
			return execute(false, first, second, "--format="+format, "--root="+peer, "--reverse", "--depth=1", "--to="+sg)
		}
		got := path(a, b)
		if got != path(b, a) || !strings.Contains(got, sg) || !strings.Contains(got, peer) || strings.Contains(got, shared) {
			t.Fatal(got)
		}
		if format == "json" {
			var r graphOutput
			if err := json.Unmarshal([]byte(got), &r); err != nil || !slices.Equal(r.Path, []string{peer, sg}) || len(r.Edges) != 1 || !r.Edges[0].CrossAccount {
				t.Fatal(got)
			}
		} else if !strings.Contains(got, "cross-account") || !strings.Contains(got, "hop=1") {
			t.Fatal(got)
		}
	}
	if got := execute(false, a, b, "--shared-only"); !strings.Contains(got, shared) || strings.Contains(got, peer) || strings.Contains(got, "missing") {
		t.Fatal(got)
	}
	if got := execute(false, a, b, "--unresolved-only"); !strings.Contains(got, "missing") || strings.Contains(got, shared) || strings.Contains(got, peer) {
		t.Fatal(got)
	}
	for _, args := range [][]string{{a, "--depth=1"}, {a, "--root=" + sg, "--depth=-1"}, {a, "--to=" + sg}, {a, "--root=" + sg, "--to="}, {a, "--root=" + sg, "--to=" + shared, "--shared-only"}} {
		execute(true, args...)
	}
	invalid := input("bad.json", `{"version":1,"version":2,"canary":1}`)
	for _, args := range [][]string{nil, {a, a}, {a, "--reverse"}, {a, "--root="}, {a, "--root=shared"}, {a, "--format=yaml"}, {a, invalid}, {a, "--cluster-arn=only"}} {
		execute(true, args...)
	}
}

func TestGraphMigrationOrder(t *testing.T) {
	resource := func(id string, targets ...string) inventory.Resource {
		r := inventory.Resource{ID: id, Ownership: "unknown"}
		for _, to := range targets {
			r.Links = append(r.Links, inventory.Link{Type: "kind", ID: to, Relation: "uses"})
		}
		return r
	}
	snapshot := inventory.Snapshot{Provider: "p", Account: "a", Region: "r", Version: inventory.Version, Collections: []inventory.Collection{{Type: "kind", Status: inventory.Complete, Resources: []inventory.Resource{resource("a", "b"), resource("b", "c"), resource("c", "b", "d"), resource("d", "d")}}}}
	if err := snapshot.Normalize(); err != nil {
		t.Fatal(err)
	}
	result, err := relationships.Build([]inventory.Snapshot{snapshot}, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "p/a/r/kind/"
	want := []relationships.Group{{Members: []string{prefix + "d"}, Cycle: true}, {Members: []string{prefix + "b", prefix + "c"}, Cycle: true}, {Members: []string{prefix + "a"}}}
	if got := slices.Collect(result.MigrationOrder.All()); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestGraphClusterScope(t *testing.T) {
	role := inventory.Resource{ID: "app", Ownership: "account"}
	aws := inventory.Snapshot{Version: 1, Provider: "aws", Account: "111111111111", Region: "global", Collections: []inventory.Collection{{Type: "aws_iam_role", Status: inventory.Complete, Resources: []inventory.Resource{role}}}}
	link := inventory.Link{Type: "aws_iam_role", Account: "111111111111", Region: "global", ID: "app", Relation: "irsa"}
	service := inventory.Resource{ID: "ns/app", Ownership: "unknown", Links: []inventory.Link{link}}
	cluster := inventory.Snapshot{Version: 1, Provider: "kubernetes", Account: "cluster", Region: "west", Collections: []inventory.Collection{{Type: "ServiceAccount", Status: inventory.Incomplete, Resources: []inventory.Resource{service}}}}
	inputs := []inventory.Snapshot{cluster, aws}
	for i := range inputs {
		if err := inputs[i].Normalize(); err != nil {
			t.Fatal(err)
		}
	}
	report, err := relationships.Build(inputs, nil, "aws/"+aws.Account+"/global/aws_iam_role/app", true)
	if err != nil {
		t.Fatal(err)
	}
	if edges := slices.Collect(report.Edges.All()); len(edges) != 1 || edges[0].CrossAccount || edges[0].From != "kubernetes/cluster/west/ServiceAccount/ns%2Fapp" {
		t.Fatal(report)
	}
	service.Links[0].Account = ""
	if _, err := relationships.Build(inputs, nil, "", false); err == nil {
		t.Fatal("accepted unscoped AWS link")
	}
}

func TestGraphSharedAWSOwner(t *testing.T) {
	const owner = "111111111111"
	const participant = "222222222222"
	const vpc = "aws/111111111111/us-west-2/aws_vpc/vpc-1"
	network := func(account string) inventory.Snapshot {
		resource := inventory.Resource{ID: "vpc-1", Ownership: "account", Evidence: []string{"caller-account"}, Config: map[string]string{"cidr": "10.0.0.0/16"}}
		if account != owner {
			resource.Ownership = "external"
			resource.OwnerAccount = owner
			resource.Evidence = []string{"foreign-account"}
		}
		return inventory.Snapshot{Provider: "aws", Account: account, Region: "us-west-2", Version: 1, Collections: []inventory.Collection{
			{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{resource}},
		}}
	}
	direct, shared := network(owner), network(participant)
	shared.Collections = append(shared.Collections,
		inventory.Collection{Type: "aws_lb", Status: inventory.Complete, Resources: []inventory.Resource{{
			ID: "lb", Ownership: "external", Links: []inventory.Link{{Type: "aws_vpc", ID: "vpc-1", Relation: "network", Inferred: true}},
		}}},
		inventory.Collection{Type: "aws_subnet", Status: inventory.Complete, Resources: []inventory.Resource{{
			ID: "subnet", Ownership: "account", Dependencies: []string{"vpc-1"},
		}}},
	)
	build := func(inputs ...inventory.Snapshot) relationships.Report {
		t.Helper()
		for i := range inputs {
			if err := inputs[i].Normalize(); err != nil {
				t.Fatal(err)
			}
		}
		r, err := relationships.Build(inputs, nil, vpc, true)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	node := func(r relationships.Report) relationships.Node {
		i, ok := r.Nodes.Find(vpc)
		if !ok {
			t.Fatalf("missing %s", vpc)
		}
		return r.Nodes.At(i)
	}
	r := build(shared)
	if r.Nodes.Len() != 3 || node(r) != (relationships.Node{Key: vpc, Ownership: "unknown", Dependents: 2}) || r.Edges.Len() != 2 {
		t.Fatal(r)
	}
	for edge := range r.Edges.All() {
		if edge.To != vpc || !edge.CrossAccount || !edge.Inferred {
			t.Fatal(edge)
		}
	}
	r = build(direct, shared)
	if !reflect.DeepEqual(r, build(shared, direct)) || node(r) != (relationships.Node{Key: vpc, Ownership: "account", Dependents: 2}) {
		t.Fatal(r)
	}
	for _, conflict := range []inventory.Resource{
		{ID: "vpc-1", Ownership: "account", Config: map[string]string{"cidr": "10.1.0.0/16"}},
		{ID: "vpc-1", Ownership: "account", Config: map[string]string{"cidr": "10.0.0.0/16"}, Links: []inventory.Link{{Type: "aws_subnet", ID: "subnet", Relation: "different"}}},
	} {
		direct.Collections[0].Resources[0] = conflict
		if _, err := relationships.Build([]inventory.Snapshot{shared, direct}, nil, "", false); err == nil {
			t.Fatal("silently combined conflicting observations")
		}
	}
}

func TestGraphGeneratedSecret(t *testing.T) {
	const cluster = "arn:aws:eks:us-east-1:111111111111:cluster/test"
	const external = "ExternalSecret.external-secrets.io"
	collection := func(kind, target, relation string) inventory.Collection {
		return inventory.Collection{Type: kind, Status: inventory.Incomplete, Resources: []inventory.Resource{{
			ID: "ns/app", Ownership: "unknown", Links: []inventory.Link{{Type: target, Relation: relation, ID: "ns/app"}},
		}}}
	}
	s := inventory.Snapshot{Version: 1, Provider: "kubernetes", Account: cluster, Region: "us-east-1", Collections: []inventory.Collection{
		collection("Deployment.apps", "Secret", "uses"),
		collection(external, "Secret", "target-secret"),
	}}
	s.Collections[1].Resources[0].Links = append(s.Collections[1].Resources[0].Links, inventory.Link{
		Type: "aws_iam_role", ID: "role", Account: "222222222222", Region: "global", Relation: "role",
	})
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	key := func(kind string) string {
		return (relationships.Identity{Provider: s.Provider, Account: cluster, Region: s.Region, Type: kind, ID: "ns/app"}).Key()
	}
	r, err := relationships.Build([]inventory.Snapshot{s}, nil, "aws/222222222222/global/aws_iam_role/role", true)
	if err != nil {
		t.Fatal(err)
	}
	want := []relationships.Group{{Members: []string{key(external)}}, {Members: []string{key("Deployment.apps")}}}
	if !reflect.DeepEqual(slices.Collect(r.MigrationOrder.All()), want) || !slices.Contains(slices.Collect(r.Edges.All()), relationships.Reference{
		From: key("Secret"), To: key(external), Relation: "generated-by", Inferred: true,
	}) || !slices.ContainsFunc(slices.Collect(r.Edges.All()), func(e relationships.Reference) bool { return e.CrossAccount && e.Relation == "role" }) {
		t.Fatal(r)
	}
}

func TestGraphDeepTraversal(t *testing.T) {
	const count = 30000
	rows := make([]inventory.Resource, count)
	for i := range rows {
		rows[i] = inventory.Resource{ID: strconv.Itoa(i), Ownership: "unknown"}
		if i > 0 {
			rows[i].Links = []inventory.Link{{Type: "kind", ID: strconv.Itoa(i - 1), Relation: "uses"}}
		}
	}
	s := inventory.Snapshot{Provider: "p", Account: "a", Region: "r", Version: inventory.Version, Collections: []inventory.Collection{{Type: "kind", Status: inventory.Complete, Resources: rows}}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	result, err := relationships.Build([]inventory.Snapshot{s}, nil, "p/a/r/kind/0", true)
	if err != nil {
		t.Fatal(err)
	}
	if result.MigrationOrder.Len() != count {
		t.Fatal("truncated migration order")
	}
	for i, g := range slices.Collect(result.MigrationOrder.All()) {
		if g.Cycle || len(g.Members) != 1 || g.Members[0] != "p/a/r/kind/"+strconv.Itoa(i) {
			t.Fatalf("order at %d: %v", i, g)
		}
	}
}
