// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"bufio"
	"cmp"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// Bound each Markdown list. JSON always carries every item.
const (
	maxItems  = 20
	maxCounts = 50
)

// CheckFormat rejects an unknown format before any evidence is read.
func CheckFormat(format string) error {
	if format != "json" && format != "markdown" && format != "html" {
		return errors.New("--format must be json, markdown or html")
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
	if format == "html" {
		if err := r.page(out); err != nil {
			return err
		}
	} else {
		r.markdown(out)
	}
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

const notice = "Offline evidence for a human reviewer. It does not authorize a migration, deletion or state change."

func (r *Report) verdict() string {
	return fmt.Sprintf("Readiness: %s. Change since the previous review: %s.", token(r.Readiness), token(r.Change))
}

func (r *Report) markdown(w *bufio.Writer) {
	d := &document{Writer: w, items: maxItems}
	fmt.Fprintf(d, "# Migration assessment\n\n**%s**\n\n%s\n", r.verdict(), notice)
	if len(r.Gates) > 0 {
		fmt.Fprintln(d)
		r.gates(d)
	}
	r.overview(d)
	r.details(d)
}

func (r *Report) gates(d *document) {
	var rows [][]string
	for _, g := range r.Gates {
		rows = append(rows, []string{token(g.Name), token(g.Result), strconv.Itoa(g.Count)})
	}
	d.table("Requested gates", []string{"Gate", "Result", "Findings"}, rows)
}

// overview answers the questions that a reviewer asks first.
func (r *Report) overview(d *document) {
	d.heading("At a glance")
	d.table("Questions and answers", []string{"Question", "Answer"}, r.answers())
	d.heading("Findings")
	r.findings(d)
	if before := r.Plan.Before; before != nil {
		d.heading("Before and now")
		now := &r.Plan.Now
		if !r.Plan.Comparable {
			d.paragraph("Evidence is missing, old or different in one of the two reviews. These numbers do not show progress.")
		}
		var rows [][]string
		for _, row := range []struct {
			label       string
			before, now int
		}{
			{"Observed", before.Resources, now.Resources},
			{"Managed by source state", before.SourceManaged, now.SourceManaged},
			{"With a destination owner", before.DestinationOwned, now.DestinationOwned},
			{"Still to move", before.Remaining, now.Remaining},
			{"Kept by a decision", before.Stays, now.Stays},
			{"Shared by several groups", before.Shared, now.Shared},
			{"Needing manual coordination", before.NeedsCoordination, now.NeedsCoordination},
			{"With something that holds back retirement", before.RetirementBlocked, now.RetirementBlocked},
		} {
			difference := "none"
			switch {
			case !r.Plan.Comparable:
				difference = "not comparable"
			case row.now != row.before:
				difference = fmt.Sprintf("%+d", row.now-row.before)
			}
			rows = append(rows, []string{row.label, strconv.Itoa(row.before), strconv.Itoa(row.now), difference})
		}
		d.table("Source resources in the previous and this review", []string{"Source resources", "Before", "Now", "Difference"}, rows)
	}
	r.order(d)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func (r *Report) answers() [][]string {
	p := &r.Plan
	now := &p.Now
	managed := fmt.Sprintf("%d of %s", now.SourceManaged, plural(now.Resources, "resource", "resources"))
	if now.OwnerUnknown > 0 {
		managed += fmt.Sprintf(". The owner of %d is unknown", now.OwnerUnknown)
	}
	if now.Unowned > 0 {
		managed += fmt.Sprintf(". No supplied state owns %d", now.Unowned)
	}
	held := fmt.Sprintf("%d of %s held back", now.RetirementBlocked, plural(now.Resources-now.External, "resource", "resources"))
	if now.External > 0 {
		held += fmt.Sprintf(". Another party manages %d more", now.External)
	}
	if !p.EvidenceComplete {
		held += ". Evidence is incomplete and can hide more"
	}
	evidence := "Nothing known to be missing"
	if problems := r.evidenceProblems(); len(problems) > 0 {
		evidence = tokens(problems)
	}
	if r.aged("fresh", "stale", "unverified", "contradictory") == 0 {
		evidence += ". Age was not checked"
	}
	changed := "No previous assessment to compare with"
	if r.New != nil {
		changed = fmt.Sprintf("%d new, %d recurring, %d resolved and %d unconfirmed blockers; %s", r.New.Count, r.Recurring.Count,
			r.Resolved.Count, r.Unconfirmed.Count, plural(len(*p.Ownership), "ownership change", "ownership changes"))
	}
	soon, expired := r.expiring()
	return [][]string{
		{"What does the source still manage?", managed},
		{"What already has a destination owner?", strconv.Itoa(now.DestinationOwned) + " of " + plural(now.Resources, "resource", "resources")},
		{"What is shared?", plural(now.Shared, "source prerequisite", "source prerequisites") + " of several groups"},
		{"What blocks retirement of the source?", held},
		{"Which evidence is missing or old?", evidence},
		{"What changed since the previous assessment?", changed},
		{"Which decisions expire soon?", fmt.Sprintf("%d within %d days; %d already expired", soon, ExpiryNotice, expired)},
		{"Which dependencies cross the boundary?", fmt.Sprintf("%d verified, %d inferred", crossings(p.VerifiedBoundary), crossings(p.InferredBoundary))},
	}
}

func (r *Report) findings(d *document) {
	var rows [][]string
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
			rows = append(rows, []string{row.label, "not compared", "not compared"})
			continue
		}
		source := 0
		for _, i := range row.bucket.Items {
			if i.Side == "source" {
				source++
			}
		}
		rows = append(rows, []string{row.label, strconv.Itoa(source), strconv.Itoa(len(row.bucket.Items) - source)})
	}
	d.table("Findings by side", []string{"Finding", "Source", "Destination"}, rows)
}

// order describes the candidate order. Verified and inferred dependencies
// never share a list.
func (r *Report) order(d *document) {
	p := &r.Plan
	if len(p.Waves) > 0 {
		d.heading("Candidate waves")
		about := "An order for reviewing what still has to move, prerequisites first. Only verified dependencies decide it. It is not an execution plan."
		if !p.EvidenceComplete {
			about += " Evidence is incomplete, so dependencies can be missing."
		}
		d.paragraph(about)
		rows := make([][]string, 0, min(len(p.Waves), d.items))
		for _, w := range p.Waves[:cap(rows)] {
			var types []string
			for _, t := range w.Types[:min(len(w.Types), 4)] {
				types = append(types, fmt.Sprintf("%d %s", t.Count, cmp.Or(token(t.Type), "of unlisted types")))
			}
			if more := len(w.Types) - 4; more > 0 {
				types = append(types, plural(more, "more type", "more types"))
			}
			rows = append(rows, []string{strconv.Itoa(w.Wave), strconv.Itoa(w.Resources), strconv.Itoa(w.NeedsCoordination), strconv.Itoa(w.Unconfirmed), strings.Join(types, ", ")})
		}
		d.table("Candidate waves", []string{"Wave", "Resources", "Need coordination", "Wave depends on a guess", "Types"}, rows)
		if more := len(p.Waves) - len(rows); more > 0 {
			d.note(fmt.Sprintf("%d more waves in the JSON report.", more))
		}
	}
	if len(p.Waves) == 0 && p.Now.Resources > 0 && !p.EvidenceComplete {
		d.heading("Candidate waves")
		d.paragraph("Nothing that was observed still has to move. Evidence is incomplete, so resources can be missing.")
	}
	r.groups(d)
	section(d, "Resources that move together", p.Together, func(t Together) string {
		nodes := t.Nodes[:min(len(t.Nodes), maxItems)]
		list := make([]string, len(nodes))
		for i, n := range nodes {
			list[i] = strconv.Itoa(n)
		}
		s := "source nodes " + strings.Join(list, ", ")
		if more := len(t.Nodes) - len(nodes); more > 0 {
			s += fmt.Sprintf(" and %d more", more)
		}
		if t.Wave > 0 {
			s = fmt.Sprintf("wave %d: %s", t.Wave, s)
		}
		return s
	})
}

// groups lists the largest open groups first. Text never has finished ones.
func (r *Report) groups(d *document) {
	open := slices.Clone(r.Plan.Groups)
	all := len(open) + r.Plan.Finished
	if all == 0 {
		return
	}
	sorting.Func(open, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.Remaining, a.Remaining), cmp.Compare(a.Group, b.Group))
	})
	d.heading("Independent groups")
	d.paragraph(fmt.Sprintf("%s, of which %d still have something to move. No verified dependency leads from one to another.",
		plural(all, "group", "groups"), len(open)))
	if len(open) == 0 {
		return
	}
	d.bullets(len(open), func(i int) string {
		g := open[i]
		s := fmt.Sprintf("group %d: %d of %s still to move, the last in wave %d", g.Group, g.Remaining, plural(g.Resources, "resource", "resources"), g.LastWave)
		if g.InferredLinks > 0 {
			s += fmt.Sprintf(". Independence is not confirmed: %s", plural(g.InferredLinks, "inferred link to another part", "inferred links to other parts"))
		}
		return s
	})
}

var effects = map[string]string{
	string(migration.LaterWave):     "something moves to a later wave",
	string(migration.JoinsTogether): "both move together",
}

var kinds = map[string]string{
	migration.CrossOtherSide:  "on the other side",
	migration.CrossStays:      "kept in the source by a decision",
	migration.CrossUnresolved: "that no inventory contains",
	migration.CrossOutside:    "of another owner or from a context inventory",
	migration.CrossConsumer:   "in the source. The one that needs it belongs to another owner or a context inventory",
}

func boundary(b Boundary) string {
	s := fmt.Sprintf("%s: %d from %s to %s %s", token(b.Side), b.Count, cmp.Or(token(b.From), "an unlisted type"), cmp.Or(token(b.To), "an unlisted type"), kinds[b.Kind])
	if b.CrossAccount {
		s += ", in another account"
	}
	return s
}

func reason(r Reason) string { return fmt.Sprintf("%s: %d", token(r.Reason), r.Count) }

func (r *Report) details(d *document) {
	p := &r.Plan
	section(d, "Dependencies to confirm (inferred)", p.Inferred, func(g Guess) string {
		return fmt.Sprintf("%s may need %s. If so, %s", subject("source", g.From, g.FromType), subject("source", g.To, g.ToType), effects[g.Effect])
	})
	if p.Omitted > 0 {
		d.note(fmt.Sprintf("%d more would also change the order, but no report lists them. Review a smaller scope to see them.", p.Omitted))
	}
	section(d, "Other inferred dependencies", p.Idle, func(t TypePairs) string {
		return fmt.Sprintf("%d from %s to %s. They would not change the order", t.Count, cmp.Or(token(t.From), "an unlisted type"), cmp.Or(token(t.To), "an unlisted type"))
	})
	section(d, "Dependencies across the boundary (verified)", p.VerifiedBoundary, boundary)
	section(d, "Dependencies across the boundary (inferred)", p.InferredBoundary, boundary)
	section(d, "Manual coordination", p.Coordination, reason)
	if p.Now.Resources > 0 {
		d.heading("What holds back retirement")
		d.paragraph("Retire consumers before what they need. A resource that is not held back still needs a person to check traffic, data and users that these files do not show.")
		if len(p.Retirement) > 0 {
			d.bullets(len(p.Retirement), func(i int) string { return reason(p.Retirement[i]) })
		}
	}
	if p.Ownership != nil {
		section(d, "Ownership changes", *p.Ownership, func(t Transfer) string {
			s := fmt.Sprintf("%s: %s to %s", subject(t.Side, t.Node, t.Type), token(t.Before), token(t.After))
			if t.Before == t.After {
				s += ", through another state or AWS owner"
			}
			return s
		})
	}
	section(d, "Reasons in the plan", p.Explanations, func(e Explanation) string {
		return token(e.Code) + ". " + e.Meaning + " " + e.Action
	})
	section(d, "Missing, old or lapsing evidence", r.Explanations, func(e Explanation) string {
		where := token(e.Code)
		if len(e.Sides) > 0 {
			where = tokens(e.Sides) + ": " + where
		}
		return where + ". " + e.Meaning + " " + e.Action
	})
	if r.New == nil {
		r.Blockers.list(d, "Blockers")
	} else {
		r.New.list(d, "New blockers")
		r.Recurring.list(d, "Recurring blockers")
		r.Resolved.list(d, "Resolved blockers")
		r.Unconfirmed.list(d, "Unconfirmed resolutions")
	}
	r.Missing.list(d, "Missing dependencies")
	r.Shared.list(d, "Shared dependencies")
	r.Conflicts.list(d, "Ownership conflicts")
	section(d, "Recorded decisions", r.Decisions, func(e Decision) string {
		line := fmt.Sprintf("%s: %s, %s", subject(e.Side, e.Node, e.Type), token(e.Classification), token(e.Status))
		if e.ExpiresSoon {
			line += fmt.Sprintf(", expires within %d days", ExpiryNotice)
		}
		return line
	})
	section(d, "Incomplete evidence", r.Evidence.Incomplete, func(g Gap) string {
		return fmt.Sprintf("%s: %s (%d nodes)", token(g.Side), token(g.Reason), g.Nodes)
	})
	section(d, "Coverage gaps", r.Evidence.Coverage, func(c Coverage) string {
		return fmt.Sprintf("%s %s: %s", token(c.Side), token(c.Type), token(c.Status))
	})
	section(d, "Evidence age", r.Evidence.Freshness, func(f Freshness) string {
		return fmt.Sprintf("%s %s: %d %s", token(f.Side), token(f.Role), f.Count, token(f.Status))
	})
	section(d, "Changes", r.Changes, func(c Change) string {
		return fmt.Sprintf("%s: %s (%d)", token(c.Side), token(c.Kind), c.Count)
	})
	section(d, "Limits", r.Limits, func(c Change) string {
		return fmt.Sprintf("%s: %s (%d)", token(c.Side), token(c.Kind), c.Count)
	})
	r.legend(d)
	r.counts(d)
	if len(r.NotSupplied) > 0 {
		d.note(fmt.Sprintf("Not supplied: %s. A side needs bindings or workspaces, never both.", tokens(r.NotSupplied)))
	}
}

func (r *Report) counts(d *document) {
	if len(r.Counts) == 0 {
		return
	}
	const title = "Counts by side, service and reason"
	if d.html {
		d.heading(title)
	} else {
		fmt.Fprintf(d, "\n<details><summary>%s</summary>\n\n", title)
	}
	rows := make([][]string, 0, min(len(r.Counts), maxCounts))
	for _, c := range r.Counts[:cap(rows)] {
		rows = append(rows, []string{token(c.Side), token(c.Service), token(c.Reason), strconv.Itoa(c.Count)})
	}
	d.table(title, []string{"Side", "Service", "Reason", "Count"}, rows)
	if more := len(r.Counts) - maxCounts; more > 0 {
		d.note(fmt.Sprintf("%d more rows in the JSON report.", more))
	}
	if !d.html {
		fmt.Fprint(d, "\n</details>\n")
	}
}

// legend explains only the terms that this report uses.
func (r *Report) legend(d *document) {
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
	section(d, "How to read this", lines, func(line string) string { return line })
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

func (b *Bucket) list(d *document, title string) {
	section(d, title, b.Items, func(i Item) string {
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
