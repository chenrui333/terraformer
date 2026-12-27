// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// A modelLink is one observed relationship, before keys or positions.
type modelLink struct {
	from, to Identity
	relation string
	inferred bool
}

type model struct {
	nodes map[string]*Node
	edges map[Reference]bool
	// Next holds direct dependencies and reach holds transitive ones.
	next, reach map[string]map[string]bool
}

func newModel(observed []Identity, links []modelLink) model {
	m := model{map[string]*Node{}, map[Reference]bool{}, map[string]map[string]bool{}, map[string]map[string]bool{}}
	for _, id := range observed {
		m.nodes[id.Key()] = &Node{Key: id.Key(), Ownership: "account"}
	}
	for _, l := range links {
		from, to := l.from.Key(), l.to.Key()
		m.edges[Reference{From: from, To: to, Relation: l.relation, Inferred: l.inferred, CrossAccount: l.from.Account != l.to.Account}] = true
		if m.nodes[to] == nil {
			m.nodes[to] = &Node{Key: to, Unresolved: true}
		}
		if m.next[from] == nil {
			m.next[from] = map[string]bool{}
		}
		if !m.next[from][to] && from != to {
			m.nodes[to].Dependents++
		}
		m.next[from][to] = true
	}
	for key := range m.nodes {
		m.reach[key] = maps.Clone(m.next[key])
		for queue := slices.Collect(maps.Keys(m.next[key])); len(queue) != 0; queue = queue[1:] {
			for to := range m.next[queue[0]] {
				if !m.reach[key][to] {
					m.reach[key][to] = true
					queue = append(queue, to)
				}
			}
		}
	}
	return m
}

// Check compares a report with the model's selected nodes.
func (m model) check(t *testing.T, got Report, selected map[string]*Node, path []string) {
	t.Helper()
	nodes, edges := []Node{}, []Reference{}
	for _, key := range slices.Sorted(maps.Keys(selected)) {
		nodes = append(nodes, *selected[key])
	}
	for e := range m.edges {
		if selected[e.From] != nil && selected[e.To] != nil {
			edges = append(edges, e)
		}
	}
	slices.SortFunc(edges, func(a, b Reference) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Relation, b.Relation), cmp.Compare(fmt.Sprint(a.Inferred), fmt.Sprint(b.Inferred)))
	})
	if list := slices.Collect(got.Edges.All()); !slices.Equal(got.Nodes.List(), nodes) || !slices.Equal(list, edges) || got.Edges.Len() != len(edges) || !slices.Equal(got.Path, path) {
		t.Fatalf("got nodes %+v, edges %+v and path %v, want %+v, %+v and %v", got.Nodes.List(), list, got.Path, nodes, edges, path)
	}
	checkModelOrder(t, got, m.reach)
	checkModelDiagrams(t, got, edges)
}

// Edges store positions and packed labels. Check random multigraphs and every
// kind of query against a model that keeps plain keys and references. Only a
// migration drops a gateway's default table, and only if the table links back.
func TestGraphModel(t *testing.T) {
	const gateway, table = "aws_ec2_transit_gateway", "aws_ec2_transit_gateway_route_table"
	ids := []string{"b", "a/1", "é", "x|\"<", "%2F", "Z", "n\nl", "a", "c d"}
	relations := []string{"uses", "we\"ird|\n<é>", "gateway", "default-association", "default-propagation"}
	scopes := []Identity{
		{Provider: "aws", Account: "111111111111", Region: "us-east-1"},
		{Provider: "aws", Account: "111111111111", Region: "us-west-2"},
		{Provider: "aws", Account: "222222222222", Region: "us-east-1"},
	}
	dropped, kept := 0, 0
	var seed uint64
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("seed %d", seed)
		}
	})
	for seed = range 600 {
		r := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // reproducible inputs, not secrets
		r.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		pool := ids[:1+r.IntN(5)]
		degree := []int{1, 2, 5, 20}[r.IntN(4)]
		var observed []Identity
		for _, id := range scopes {
			for _, id.Type = range []string{gateway, table} {
				for _, id.ID = range pool {
					if r.IntN(4) != 0 {
						observed = append(observed, id)
					}
				}
			}
		}
		var links []modelLink
		for _, from := range observed {
			for range r.IntN(degree) {
				to := from
				if r.IntN(2) == 0 {
					to = scopes[r.IntN(len(scopes))]
				}
				to.Type, to.ID = []string{gateway, table}[r.IntN(2)], pool[r.IntN(len(pool))]
				links = append(links, modelLink{from, to, relations[r.IntN(len(relations))], r.IntN(2) == 0})
				if r.IntN(3) == 0 && slices.Contains(observed, to) {
					links = append(links, modelLink{to, from, "gateway", r.IntN(2) == 0})
				}
			}
		}
		var inputs []inventory.Snapshot
		for _, scope := range scopes {
			s := inventory.Snapshot{Version: 1, Provider: scope.Provider, Account: scope.Account, Region: scope.Region}
			for _, kind := range []string{gateway, table} {
				rows := []inventory.Resource{}
				for _, id := range observed {
					if id.Account != scope.Account || id.Region != scope.Region || id.Type != kind {
						continue
					}
					row := inventory.Resource{ID: id.ID, Ownership: "account"}
					for _, l := range links {
						if l.from == id {
							link := inventory.Link{Type: l.to.Type, ID: l.to.ID, Account: l.to.Account, Region: l.to.Region, Relation: l.relation, Inferred: l.inferred}
							row.Links = append(row.Links, link, link)
						}
					}
					rows = append(rows, row)
				}
				s.Collections = append(s.Collections, inventory.Collection{Type: kind, Status: inventory.Complete, Resources: rows})
			}
			if err := s.Normalize(); err != nil {
				t.Fatal(err)
			}
			inputs = append(inputs, s)
		}
		ordered := newModel(observed, slices.DeleteFunc(slices.Clone(links), func(l modelLink) bool {
			if l.from.Type != gateway || l.to.Type != table || !strings.HasPrefix(l.relation, "default-") {
				return false
			}
			if l.from.Account == l.to.Account && l.from.Region == l.to.Region && slices.ContainsFunc(links, func(back modelLink) bool {
				return back.from == l.to && back.to == l.from && back.relation == "gateway"
			}) {
				dropped++
				return true
			}
			kept++
			return false
		}))
		migration, err := BuildMigration(inputs)
		if err != nil {
			t.Fatal(err)
		}
		ordered.check(t, migration, ordered.nodes, nil)
		full := newModel(observed, links)
		nodes, next := full.nodes, full.next
		keys := slices.Sorted(maps.Keys(nodes))
		for range 12 {
			var q Query
			selected := maps.Clone(nodes)
			var path []string
			if len(keys) != 0 && r.IntN(4) != 0 {
				q.Root, q.Reverse = keys[r.IntN(len(keys))], r.IntN(2) == 0
				if r.IntN(2) == 0 {
					depth := r.IntN(4)
					q.Depth = &depth
				}
				if r.IntN(2) == 0 {
					q.To = keys[r.IntN(len(keys))]
				}
				// Extend every shortest route in key order, so the first
				// route to reach a node is also the preferred one.
				routes := map[string][]string{q.Root: {q.Root}}
				layer := []string{q.Root}
				for depth := 0; len(layer) != 0 && (q.Depth == nil || depth < *q.Depth); depth++ {
					var found []string
					for _, from := range layer {
						for _, to := range keys {
							if (!q.Reverse && next[from][to] || q.Reverse && next[to][from]) && routes[to] == nil {
								routes[to] = append(slices.Clone(routes[from]), to)
								found = append(found, to)
							}
						}
					}
					layer = found
				}
				path = routes[q.To]
				maps.DeleteFunc(selected, func(key string, _ *Node) bool {
					return routes[key] == nil || q.To != "" && !slices.Contains(path, key)
				})
			}
			if q.To == "" {
				q.SharedOnly, q.UnresolvedOnly = r.IntN(3) == 0, r.IntN(3) == 0
			}
			if q.SharedOnly || q.UnresolvedOnly {
				match := func(n *Node) bool {
					return (!q.SharedOnly || n.Dependents > 1) && (!q.UnresolvedOnly || n.Unresolved)
				}
				scope := maps.Clone(selected)
				maps.DeleteFunc(selected, func(key string, n *Node) bool {
					return !match(n) && !slices.ContainsFunc(slices.Collect(maps.Keys(next[key])), func(to string) bool { return scope[to] != nil && match(scope[to]) })
				})
			}
			got, err := Explore(inputs, nil, q)
			if q.To != "" && path == nil {
				if err == nil {
					t.Fatalf("%+v found a path", q)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%+v: %v", q, err)
			}
			full.check(t, got, selected, path)

			r.Shuffle(len(inputs), func(i, j int) { inputs[i], inputs[j] = inputs[j], inputs[i] })
			for _, s := range inputs {
				r.Shuffle(len(s.Collections), func(i, j int) { s.Collections[i], s.Collections[j] = s.Collections[j], s.Collections[i] })
				for _, c := range s.Collections {
					rows := c.Resources
					r.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
					for _, row := range rows {
						r.Shuffle(len(row.Links), func(i, j int) { row.Links[i], row.Links[j] = row.Links[j], row.Links[i] })
					}
				}
			}
			if again, err := Explore(inputs, nil, q); err != nil || !reflect.DeepEqual(got, again) {
				t.Fatalf("%+v: input order changed the report: %v", q, err)
			}
		}
	}
	if dropped == 0 || kept == 0 {
		t.Fatalf("model covered %d dropped and %d kept default tables", dropped, kept)
	}
}

// Each observed, selected node belongs to one group, after its dependencies.
func checkModelOrder(t *testing.T, r Report, reach map[string]map[string]bool) {
	t.Helper()
	group := map[string]int{}
	for i, g := range r.MigrationOrder.Groups() {
		if !slices.IsSorted(g.Members) {
			t.Fatalf("unsorted group %v", g)
		}
		for _, key := range g.Members {
			group[key] = i
			if g.Cycle != reach[key][key] {
				t.Fatalf("wrong cycle flag: %v", g)
			}
		}
	}
	observed := 0
	for _, n := range r.Nodes.List() {
		if n.Unresolved {
			continue
		}
		observed++
		if _, ok := group[n.Key]; !ok {
			t.Fatalf("missing %q from %v", n.Key, r.MigrationOrder.Groups())
		}
		for to := range reach[n.Key] {
			if g, ok := group[to]; ok && (g > group[n.Key] || (g == group[n.Key]) != reach[to][n.Key]) {
				t.Fatalf("%q precedes its dependency %q: %v", n.Key, to, r.MigrationOrder.Groups())
			}
		}
	}
	if len(group) != observed {
		t.Fatalf("unexpected members: %v", r.MigrationOrder.Groups())
	}
}

func checkModelDiagrams(t *testing.T, r Report, edges []Reference) {
	t.Helper()
	position := func(key string) int {
		return slices.IndexFunc(r.Nodes.List(), func(n Node) bool { return n.Key == key })
	}
	var dot, mermaid strings.Builder
	for g := range r.MigrationOrder.All() {
		if !g.Cycle {
			continue
		}
		mermaid.WriteString("|")
		for _, key := range g.Members {
			fmt.Fprintf(&mermaid, "    n%d\n", position(key))
		}
	}
	cycles := strings.Split(mermaid.String(), "|")[1:]
	mermaid.Reset()
	for _, e := range edges {
		style, arrow := "solid", "-->"
		if e.Inferred {
			style, arrow = "dashed", "-.->"
		}
		fmt.Fprintf(&dot, "  %q -> %q [label=%q, style=%s];\n", e.From, e.To, e.label(), style)
		fmt.Fprintf(&mermaid, "  n%d %s|\"%s\"| n%d\n", position(e.From), arrow, mermaidText(e.label()), position(e.To))
	}
	var out bytes.Buffer
	if err := r.DOT(&out); err != nil || !strings.HasSuffix(out.String(), "];\n"+dot.String()+"}\n") && !strings.HasSuffix(out.String(), " }\n"+dot.String()+"}\n") && r.Nodes.Len() != 0 {
		t.Fatalf("got %s, want edges %s: %v", out.String(), dot.String(), err)
	}
	out.Reset()
	if err := r.Mermaid(&out); err != nil || !strings.HasSuffix(out.String(), "\n"+mermaid.String()) {
		t.Fatalf("got %s, want edges %s: %v", out.String(), mermaid.String(), err)
	}
	for _, members := range cycles {
		if !strings.Contains(out.String(), "[cycle]\n"+members+"  end\n") {
			t.Fatalf("missing cycle %q in %s", members, out.String())
		}
	}
}
