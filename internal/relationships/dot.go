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
	hops := r.hops()
	for _, n := range r.Nodes {
		label := n.Key + "\n" + n.summary(hops)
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
		style := "solid"
		if e.Inferred {
			style = "dashed"
		}
		fmt.Fprintf(w, "  %q -> %q [label=%q, style=%s];\n", e.From, e.To, e.label(), style)
	}
	fmt.Fprintln(w, "}")
	return w.Flush()
}
