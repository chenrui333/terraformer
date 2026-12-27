// SPDX-License-Identifier: Apache-2.0

package relationships_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestGraphQuery(t *testing.T) {
	const prefix = "p/a/r/t/"
	const start, left, right, end = prefix + "z", prefix + "a", prefix + "b", "p/b/r/t/end"
	row := func(id string, links ...inventory.Link) inventory.Resource {
		return inventory.Resource{ID: id, Ownership: "unknown", Links: links}
	}
	link := func(id string) inventory.Link { return inventory.Link{ID: id, Type: "t", Relation: "uses"} }
	foreign := inventory.Link{ID: "end", Account: "b", Type: "t", Relation: "peer", Inferred: true}
	s := inventory.Snapshot{Version: 1, Provider: "p", Account: "a", Region: "r", Collections: []inventory.Collection{{
		Type: "t", Status: inventory.Incomplete, Resources: []inventory.Resource{
			row("z", link("b"), link("a")), row("b", foreign), row("a", link("z"), foreign, inventory.Link{ID: "end", Account: "b", Type: "t", Relation: "other"}),
			row("alone"),
		},
	}}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	inputs := []inventory.Snapshot{s}
	query := func(q relationships.Query, want ...string) relationships.Report {
		t.Helper()
		r, err := relationships.Explore(inputs, nil, q)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, n := range r.Nodes.List() {
			keys = append(keys, n.Key)
		}
		if !slices.Equal(keys, want) || r.Coverage["p/a/r/t"] != inventory.Incomplete {
			t.Fatalf("%+v: got %+v, want %v", q, r, want)
		}
		return r
	}
	zero, one, two := 0, 1, 2
	query(relationships.Query{Root: start, Depth: &zero}, start)
	query(relationships.Query{Root: start, Depth: &one}, left, right, start)
	query(relationships.Query{Root: end, Reverse: true, Depth: &one}, left, right, end)
	query(relationships.Query{Root: start, Depth: &one, UnresolvedOnly: true})
	query(relationships.Query{SharedOnly: true, UnresolvedOnly: true}, left, right, end)
	query(relationships.Query{Root: left, Depth: &one, SharedOnly: true}, left, end)
	for _, reverse := range []bool{false, true} {
		want := []string{start, left, end}
		if reverse {
			slices.Reverse(want)
		}
		r := query(relationships.Query{Root: want[0], To: want[2], Depth: &two, Reverse: reverse}, left, start, end)
		if !slices.Equal(r.Path, want) || r.Edges.Len() != 4 || !slices.Contains(slices.Collect(r.Edges.All()), relationships.Reference{From: left, To: end, Relation: "peer", Inferred: true, CrossAccount: true}) || !reflect.DeepEqual(r.MigrationOrder.Groups(), []relationships.Group{{Members: []string{left, start}, Cycle: true}}) {
			t.Fatalf("reverse=%t: %+v", reverse, r)
		}
	}
	if r := query(relationships.Query{Root: end, To: end, Depth: &zero}, end); !slices.Equal(r.Path, []string{end}) || r.MigrationOrder.Len() != 0 {
		t.Fatal(r)
	}
	for _, q := range []relationships.Query{{Root: start, To: end, Depth: &one}, {Root: end, To: start}, {Root: start, To: prefix + "alone"}, {Root: start, To: "unknown"}} {
		if _, err := relationships.Explore(inputs, nil, q); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
}

func TestGraphQueryHiddenDependencies(t *testing.T) {
	const prefix = "p/a/r/t/"
	row := func(id string, targets ...string) inventory.Resource {
		r := inventory.Resource{ID: id, Ownership: "unknown"}
		for _, target := range targets {
			r.Links = append(r.Links, inventory.Link{ID: target, Type: "t", Relation: "uses"})
		}
		return r
	}
	one := 1
	for _, tc := range []struct {
		name string
		a    inventory.Resource
		want []relationships.Group
	}{
		{"chain", row("a"), []relationships.Group{
			{Members: []string{prefix + "a"}},
			{Members: []string{prefix + "z"}},
			{Members: []string{prefix + "r"}},
		}},
		{"cycle", row("a", "z"), []relationships.Group{
			{Members: []string{prefix + "a", prefix + "z"}, Cycle: true},
			{Members: []string{prefix + "r"}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := inventory.Snapshot{Version: 1, Provider: "p", Account: "a", Region: "r", Collections: []inventory.Collection{{
				Type: "t", Status: inventory.Complete, Resources: []inventory.Resource{
					tc.a, row("r", "a", "z"), row("x", "a"), row("z", "x"),
				},
			}}}
			if err := s.Normalize(); err != nil {
				t.Fatal(err)
			}
			report, err := relationships.Explore([]inventory.Snapshot{s}, nil, relationships.Query{Root: prefix + "r", Depth: &one})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(report.MigrationOrder.Groups(), tc.want) || report.Nodes.Len() != 3 ||
				slices.ContainsFunc(slices.Collect(report.Edges.All()), func(e relationships.Reference) bool { return e.From == prefix+"x" || e.To == prefix+"x" }) {
				t.Fatalf("got %+v, want order %+v without x", report, tc.want)
			}
		})
	}
}

func TestGraphMermaidLabels(t *testing.T) {
	const key = "x\"]\nclick n0"
	r := relationships.Report{
		Coverage:       map[string]string{"scope\nother": "denied"},
		Nodes:          relationships.NodesOf(relationships.Node{Key: key, Ownership: "unknown"}),
		Edges:          relationships.ReferencesOf(relationships.Reference{From: key, To: key, Relation: "a|\"\n<b>%%", Inferred: true}),
		MigrationOrder: relationships.OrderOf(relationships.Group{Members: []string{key}, Cycle: true}),
	}
	var out strings.Builder
	if err := r.Mermaid(&out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\nclick") || strings.Contains(out.String(), "\nother") || strings.Contains(out.String(), "<b>") ||
		!strings.Contains(out.String(), "subgraph c0 [cycle]") || !strings.Contains(out.String(), "#124;#34;") || !strings.Contains(out.String(), "-.->") {
		t.Fatal(out.String())
	}
}
