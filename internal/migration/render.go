// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"bufio"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Render uses ordinal references for text, including diagrams. Untrusted
// names and free-form strings cannot become Markdown or graph directives.
func (r Report) Render(w io.Writer, format string) error {
	if format == "json" {
		// Same bytes as json.Encoder, which would first buffer all of them.
		return jsonv2.MarshalEncode(jsontext.NewEncoder(w, json.DefaultOptionsV1()), r)
	}
	out := bufio.NewWriter(w)
	switch format {
	case "summary", "markdown":
		if format == "markdown" {
			fmt.Fprintln(out, "# Migration review")
		}
		fmt.Fprintf(out, "Review only. Observations do not authorize deletion or migration. Nodes: %d; edges: %d; outcome: %d; findings: %s\n", len(r.Nodes), len(r.Edges), r.ExitCode, strings.Join(r.Reasons, ", "))
		if r.Destination != nil {
			fmt.Fprintf(out, "Mapped pairs: %d. State numbers are local to each side.\n", len(r.Matches))
			for _, d := range r.Decisions {
				fmt.Fprintf(out, "- Decision: %s %s (%s)", d.Side, d.Classification, d.Status)
				if d.Node != 0 {
					fmt.Fprintf(out, " — #%d", d.Node)
				}
				fmt.Fprintln(out)
			}
			if format == "markdown" {
				fmt.Fprintln(out, "\n## Source")
			}
		}
		if r.ImpactRoot != 0 {
			fmt.Fprintf(out, "Potential dependents of #%d (including inferred paths): %v\n", r.ImpactRoot, r.Impact)
		}
		if format == "markdown" {
			fmt.Fprintln(out, "\n| Node | Resource type | Item | Stage | Cycle | Dependents | States | Reasons |\n|---|---|---|---|---|---|---|---|")
			for _, n := range r.Nodes {
				fmt.Fprintf(out, "| %d | %s | %d | %d | %d | %d | %v | %s |\n", n.Number, n.Type, n.Item, n.Stage, n.Cycle, n.Dependents, n.States, strings.Join(n.Reasons, ", "))
			}
			for _, c := range r.Changes {
				fmt.Fprintf(out, "\n- %s #%d → #%d: %s (%s)\n", c.Type, c.Left, c.Right, c.Field, c.Kind)
			}
		}
		if r.Destination != nil {
			fmt.Fprintln(out, "\nDestination ownership and dependencies:")
			if err := r.Destination.Render(out, format); err != nil {
				return err
			}
		}
	case "mermaid", "dot":
		dot := format == "dot"
		if dot {
			fmt.Fprintln(out, "digraph review {")
		} else {
			fmt.Fprintln(out, "flowchart LR")
		}
		for _, n := range r.Nodes {
			if dot {
				fmt.Fprintf(out, "  n%d [label=\"%d: %s\"];\n", n.Number, n.Number, n.Type)
			} else {
				fmt.Fprintf(out, "  n%d[\"%d: %s\"]\n", n.Number, n.Number, n.Type)
			}
		}
		for _, e := range r.Edges {
			if dot {
				style := "solid"
				if e.Inferred {
					style = "dashed"
				}
				fmt.Fprintf(out, "  n%d -> n%d [style=%s];\n", e.From, e.To, style)
			} else {
				arrow := "-->"
				if e.Inferred {
					arrow = "-.->"
				}
				fmt.Fprintf(out, "  n%d %s n%d\n", e.From, arrow, e.To)
			}
		}
		if dot {
			fmt.Fprintln(out, "}")
		}
	default:
		return errors.New("unknown migration report format")
	}
	return out.Flush()
}
