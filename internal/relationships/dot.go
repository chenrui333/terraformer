// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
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
	for _, n := range r.Nodes.All() {
		label := n.Key + "\n" + n.summary(hops)
		fmt.Fprintf(w, "  %q [label=%q];\n", n.Key, label)
	}
	i := 0
	for members, cycle := range r.MigrationOrder.groups() {
		if cycle {
			fmt.Fprintf(w, "  subgraph cluster_%d { label=\"cycle\";", i)
			for _, m := range members {
				fmt.Fprintf(w, " %q;", r.MigrationOrder.nodes.Key(int(m>>memberShift)))
			}
			fmt.Fprintln(w, " }")
		}
		i++
	}
	// Formatting would allocate for every argument of every edge.
	label := r.Edges.labels(func(e Reference) string { return strconv.Quote(e.label()) })
	var line []byte
	for _, ref := range r.Edges.refs {
		style := "solid"
		if ref.label&flagInferred != 0 {
			style = "dashed"
		}
		line = append(line[:0], "  "...)
		line = r.Edges.nodes.appendQuoted(line, ref.from, strconv.Quote)
		line = append(line, " -> "...)
		line = r.Edges.nodes.appendQuoted(line, ref.to, strconv.Quote)
		line = append(line, " [label="...)
		line = append(line, label(ref)...)
		line = append(line, ", style="...)
		line = append(line, style...)
		line = append(line, "];\n"...)
		if _, err := w.Write(line); err != nil {
			return err
		}
	}
	fmt.Fprintln(w, "}")
	return w.Flush()
}
