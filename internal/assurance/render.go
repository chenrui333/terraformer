// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"bufio"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Bound each Markdown list. JSON always carries every item.
const (
	maxItems  = 20
	maxCounts = 50
)

// CheckFormat rejects an unknown format before any evidence is read.
func CheckFormat(format string) error {
	if format != "json" && format != "markdown" {
		return errors.New("--format must be json or markdown")
	}
	return nil
}

func (r *Report) Render(w io.Writer, format string) error {
	if err := CheckFormat(format); err != nil {
		return err
	}
	if format == "json" {
		// Same bytes as json.Encoder, which would first buffer all of them.
		return jsonv2.MarshalEncode(jsontext.NewEncoder(w, json.DefaultOptionsV1()), r)
	}
	out := bufio.NewWriter(w)
	r.markdown(out)
	return out.Flush()
}

// token keeps a code readable and inert: nothing else can open a link, tag,
// mention, code span or table cell in rendered Markdown.
func token(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' {
			return c
		}
		return '?'
	}, s)
}

func tokens(list []string) string {
	safe := make([]string, len(list))
	for i, s := range list {
		safe[i] = token(s)
	}
	return strings.Join(safe, ", ")
}

func (r *Report) markdown(out io.Writer) {
	fmt.Fprintf(out, "# Migration assessment\n\n**Readiness: %s. Change since the previous review: %s.**\n\n", token(r.Readiness), token(r.Change))
	fmt.Fprintln(out, "Offline evidence for a human reviewer. It does not authorize a migration, deletion or state change.")
	if len(r.Gates) > 0 {
		fmt.Fprint(out, "\n| Gate | Result | Findings |\n|---|---|---|\n")
		for _, g := range r.Gates {
			fmt.Fprintf(out, "| %s | %s | %d |\n", token(g.Name), token(g.Result), g.Count)
		}
	}
	fmt.Fprint(out, "\n| Finding | Source | Destination |\n|---|---|---|\n")
	for _, row := range []struct {
		label  string
		bucket *Bucket
	}{
		{"Proceed to manual review", &r.ManualReview},
		{"Blockers", &r.Blockers},
		{"New blockers", r.New},
		{"Recurring blockers", r.Recurring},
		{"Resolved blockers", r.Resolved},
		{"Unconfirmed resolutions", r.Unconfirmed},
		{"Missing dependencies", &r.Missing},
		{"Shared dependencies", &r.Shared},
		{"Ownership conflicts", &r.Conflicts},
	} {
		if row.bucket == nil {
			fmt.Fprintf(out, "| %s | not compared | not compared |\n", row.label)
			continue
		}
		source := 0
		for _, i := range row.bucket.Items {
			if i.Side == "source" {
				source++
			}
		}
		fmt.Fprintf(out, "| %s | %d | %d |\n", row.label, source, len(row.bucket.Items)-source)
	}
	section(out, "Missing, old or lapsing evidence", r.Explanations, func(e Explanation) string {
		where := token(e.Code)
		if len(e.Sides) > 0 {
			where = tokens(e.Sides) + ": " + where
		}
		return where + ". " + e.Meaning + " " + e.Action
	})
	if r.New == nil {
		r.Blockers.list(out, "Blockers")
	} else {
		r.New.list(out, "New blockers")
		r.Recurring.list(out, "Recurring blockers")
		r.Resolved.list(out, "Resolved blockers")
		r.Unconfirmed.list(out, "Unconfirmed resolutions")
	}
	r.Missing.list(out, "Missing dependencies")
	r.Shared.list(out, "Shared dependencies")
	r.Conflicts.list(out, "Ownership conflicts")
	section(out, "Recorded decisions", r.Decisions, func(d Decision) string {
		line := fmt.Sprintf("%s: %s, %s", subject(d.Side, d.Node, d.Type), token(d.Classification), token(d.Status))
		if d.ExpiresSoon {
			line += fmt.Sprintf(", expires within %d days", ExpiryNotice)
		}
		return line
	})
	section(out, "Incomplete evidence", r.Evidence.Incomplete, func(g Gap) string {
		return fmt.Sprintf("%s: %s (%d nodes)", token(g.Side), token(g.Reason), g.Nodes)
	})
	section(out, "Coverage gaps", r.Evidence.Coverage, func(c Coverage) string {
		return fmt.Sprintf("%s %s: %s", token(c.Side), token(c.Type), token(c.Status))
	})
	section(out, "Evidence age", r.Evidence.Freshness, func(f Freshness) string {
		return fmt.Sprintf("%s %s: %d %s", token(f.Side), token(f.Role), f.Count, token(f.Status))
	})
	section(out, "Changes", r.Changes, func(c Change) string {
		return fmt.Sprintf("%s: %s (%d)", token(c.Side), token(c.Kind), c.Count)
	})
	section(out, "Limits", r.Limits, func(c Change) string {
		return fmt.Sprintf("%s: %s (%d)", token(c.Side), token(c.Kind), c.Count)
	})
	r.legend(out)
	if len(r.Counts) > 0 {
		fmt.Fprint(out, "\n<details><summary>Counts by side, service and reason</summary>\n\n| Side | Service | Reason | Count |\n|---|---|---|---|\n")
		for _, c := range r.Counts[:min(len(r.Counts), maxCounts)] {
			fmt.Fprintf(out, "| %s | %s | %s | %d |\n", token(c.Side), token(c.Service), token(c.Reason), c.Count)
		}
		if more := len(r.Counts) - maxCounts; more > 0 {
			fmt.Fprintf(out, "\n%d more rows in the JSON report.\n", more)
		}
		fmt.Fprint(out, "\n</details>\n")
	}
	if len(r.NotSupplied) > 0 {
		fmt.Fprintf(out, "\nNot supplied: %s. A side needs bindings or workspaces, never both.\n", tokens(r.NotSupplied))
	}
}

// legend explains only the terms that this report uses.
func (r *Report) legend(out io.Writer) {
	var lines []string
	if r.New != nil {
		lines = append(lines, "New and recurring blockers can overlap: a resource that was already blocked appears in both when it gains another problem.")
	}
	if slices.ContainsFunc(r.Gates, func(g Gate) bool { return g.Result == NotEvaluable }) {
		lines = append(lines, "not_evaluable: the gate found nothing, but the evidence cannot rule it out. It does not pass.")
	}
	if len(r.Evidence.Incomplete) > 0 {
		lines = append(lines, "Incomplete evidence with 0 nodes concerns the whole side, such as a context inventory or state for a type that was not scanned.")
	}
	if len(lines) == 0 {
		return
	}
	fmt.Fprint(out, "\n## How to read this\n\n")
	for _, line := range lines {
		fmt.Fprintf(out, "- %s\n", line)
	}
}

func subject(side string, node int, kind string) string {
	s := token(side)
	if node != 0 {
		s += " node " + strconv.Itoa(node)
	}
	if kind != "" {
		s += " " + token(kind)
	}
	return s
}

func (b *Bucket) list(out io.Writer, title string) {
	section(out, title, b.Items, func(i Item) string {
		s := subject(i.Side, i.Node, i.Type)
		if len(i.Reasons) > 0 {
			s += ": " + tokens(i.Reasons)
		}
		if i.Findings > 1 {
			s += fmt.Sprintf(" (%d findings)", i.Findings)
		}
		return s
	})
}

func section[T any](out io.Writer, title string, items []T, line func(T) string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(out, "\n## %s\n\n", title)
	for _, i := range items[:min(len(items), maxItems)] {
		fmt.Fprintf(out, "- %s\n", line(i))
	}
	if more := len(items) - maxItems; more > 0 {
		fmt.Fprintf(out, "- %d more in the JSON report\n", more)
	}
}
