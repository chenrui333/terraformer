// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

func (r Report) hops() map[string]int {
	if len(r.Path) == 0 {
		return nil
	}
	hops := make(map[string]int, len(r.Path))
	for i, key := range r.Path {
		hops[key] = i
	}
	return hops
}

func (n Node) summary(hops map[string]int) string {
	status := n.Ownership
	if n.Unresolved {
		status = "unresolved"
	}
	label := fmt.Sprintf("%s; dependents=%d", status, n.Dependents)
	if hop, ok := hops[n.Key]; ok {
		label += fmt.Sprintf("; hop=%d", hop)
	}
	return label
}

func (e Reference) label() string {
	label := e.Relation
	if e.Inferred {
		label += " (inferred)"
	}
	if e.CrossAccount {
		label += " (cross-account)"
	}
	return label
}

// Mermaid uses decimal entities without a leading ampersand. Keep arbitrary
// inventory text out of the diagram grammar, including directives and HTML.
func mermaidText(s string) string {
	var b strings.Builder
	start := 0
	for i, c := range s {
		if c >= ' ' && c <= '~' && !strings.ContainsRune("\"`#%&<>|\\", c) {
			continue
		}
		b.WriteString(s[start:i])
		fmt.Fprintf(&b, "#%d;", c)
		_, size := utf8.DecodeRuneInString(s[i:])
		start = i + size
	}
	if start == 0 {
		return s
	}
	b.WriteString(s[start:])
	return b.String()
}

// Mermaid uses synthetic identifiers; node keys are labels, never syntax.
func (r Report) Mermaid(out io.Writer) error {
	w := bufio.NewWriter(out)
	fmt.Fprintln(w, "flowchart LR")
	for _, scope := range slices.Sorted(maps.Keys(r.Coverage)) {
		fmt.Fprintf(w, "  %%%% %s: %s\n", mermaidText(scope), mermaidText(r.Coverage[scope]))
	}
	hops := r.hops()
	ids := make(map[string]int, len(r.Nodes))
	for i, n := range r.Nodes {
		ids[n.Key] = i
		fmt.Fprintf(w, "  n%d[\"%s<br/>%s\"]\n", i, mermaidText(n.Key), mermaidText(n.summary(hops)))
	}
	for i, g := range r.MigrationOrder {
		if !g.Cycle {
			continue
		}
		fmt.Fprintf(w, "  subgraph c%d [cycle]\n", i)
		for _, k := range g.Members {
			fmt.Fprintf(w, "    n%d\n", ids[k])
		}
		fmt.Fprintln(w, "  end")
	}
	for _, e := range r.Edges {
		arrow := "-->"
		if e.Inferred {
			arrow = "-.->"
		}
		fmt.Fprintf(w, "  n%d %s|\"%s\"| n%d\n", ids[e.From], arrow, mermaidText(e.label()), ids[e.To])
	}
	return w.Flush()
}
