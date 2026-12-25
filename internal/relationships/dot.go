// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

var dotComment = strings.NewReplacer("\n", `\n`, "\r", `\r`)

// DOT keeps edge direction even when the selection was made in reverse.
func (r Report) DOT(out io.Writer) error {
	w := bufio.NewWriter(out)
	fmt.Fprintln(w, "digraph inventory {")
	for _, scope := range slices.Sorted(maps.Keys(r.Coverage)) {
		fmt.Fprintf(w, "  // %s: %s\n", dotComment.Replace(scope), dotComment.Replace(r.Coverage[scope]))
	}
	for _, n := range r.Nodes {
		status := n.Ownership
		if n.Unresolved {
			status = "unresolved"
		}
		label := fmt.Sprintf("%s\n%s; dependents=%d", n.Key, status, n.Dependents)
		fmt.Fprintf(w, "  %q [label=%q];\n", n.Key, label)
	}
	for i, g := range r.MigrationOrder {
		if !g.Cycle {
			continue
		}
		fmt.Fprintf(w, "  subgraph cluster_%d { label=\"cycle\";", i)
		for _, k := range g.Members {
			fmt.Fprintf(w, " %q;", k)
		}
		fmt.Fprintln(w, " }")
	}
	for _, e := range r.Edges {
		label, style := e.Relation, "solid"
		if e.Inferred {
			label += " (inferred)"
			style = "dashed"
		}
		if e.CrossAccount {
			label += " (cross-account)"
		}
		fmt.Fprintf(w, "  %q -> %q [label=%q, style=%s];\n", e.From, e.To, label, style)
	}
	fmt.Fprintln(w, "}")
	return w.Flush()
}
