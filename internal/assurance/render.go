// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"bufio"
	"cmp"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/document"
	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// Bound each Markdown list. JSON always carries every item.
const (
	maxItems  = 20
	maxCounts = 50
)

func (r *Report) Render(w io.Writer, format string) error {
	if err := document.CheckFormat(format); err != nil {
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

const notice = "Offline evidence for a human reviewer. It does not authorize a migration, deletion or state change."

func (r *Report) verdict() string {
	return fmt.Sprintf("Readiness: %s. Change since the previous review: %s.", document.Token(r.Readiness), document.Token(r.Change))
}

func (r *Report) markdown(w *bufio.Writer) {
	d := &document.Document{Writer: w, Items: maxItems}
	fmt.Fprintf(d, "# Migration assessment\n\n**%s**\n\n%s\n", r.verdict(), notice)
	if len(r.Gates) > 0 {
		fmt.Fprintln(d)
		r.gates(d)
	}
	r.overview(d)
	r.details(d)
}

func (r *Report) gates(d *document.Document) {
	var rows [][]string
	for _, g := range r.Gates {
		rows = append(rows, []string{document.Token(g.Name), document.Token(g.Result), strconv.Itoa(g.Count)})
	}
	d.Table("Requested gates", []string{"Gate", "Result", "Findings"}, rows)
}

// overview answers the questions that a reviewer asks first.
func (r *Report) overview(d *document.Document) {
	d.Heading("At a glance")
	d.Table("Questions and answers", []string{"Question", "Answer"}, r.answers())
	d.Heading("Findings")
	r.findings(d)
	r.progress(d)
	if before := r.Plan.Before; before != nil {
		d.Heading("Before and now")
		now := &r.Plan.Now
		if !r.Plan.Comparable {
			d.Paragraph("Evidence is missing, old or different in one of the two reviews. These numbers do not show progress.")
		}
		var rows [][]string
		type change struct {
			label       string
			before, now int
		}
		var gone []change
		if r.Progress != nil {
			last := r.Progress.Reviews[len(r.Progress.Reviews)-2:]
			gone = []change{{"No longer in the source", last[0].Gone, last[1].Gone}}
		}
		for _, row := range append([]change{
			{"Observed", before.Resources, now.Resources},
			{"Managed by source state", before.SourceManaged, now.SourceManaged},
			{"With a destination owner", before.DestinationOwned, now.DestinationOwned},
			{"Still to move", before.Remaining, now.Remaining},
			{"Kept by a decision", before.Stays, now.Stays},
			{"Shared by several groups", before.Shared, now.Shared},
			{"Needing manual coordination", before.NeedsCoordination, now.NeedsCoordination},
			{"With something that holds back retirement", before.RetirementBlocked, now.RetirementBlocked},
		}, gone...) {
			difference := "none"
			switch {
			case !r.Plan.Comparable:
				difference = "not comparable"
			case row.now != row.before:
				difference = fmt.Sprintf("%+d", row.now-row.before)
			}
			rows = append(rows, []string{row.label, strconv.Itoa(row.before), strconv.Itoa(row.now), difference})
		}
		d.Table("Source resources in the previous and this review", []string{"Source resources", "Before", "Now", "Difference"}, rows)
	}
	r.retirement(d)
	r.order(d)
}

var stateWords = map[string]string{
	FindingNew:        "Only the last review reports them",
	FindingReturned:   "They were solved once and are back",
	FindingRecurring:  "Earlier reviews report them too",
	FindingUnverified: "Not reported any more, but the evidence cannot show why",
	FindingSolved:     "Newer and complete evidence no longer shows them",
	FindingAccepted:   "The mapping now expects the difference",
	FindingGone:       "A newer and complete scan no longer shows the resource",
}

// progress follows findings through every review, not only the last two.
func (r *Report) progress(d *document.Document) {
	p := r.Progress
	if p == nil {
		return
	}
	d.Heading("Progress")
	d.Paragraph(fmt.Sprintf("%s, numbered from the oldest. The last one is this assessment.", plural(len(p.Reviews), "review", "reviews")))
	if len(p.Reviews) > 2 {
		var rows [][]string
		for _, x := range p.Reviews {
			evidence, compared := "complete", "yes"
			if !x.EvidenceComplete {
				evidence = "incomplete"
			}
			if x.Review == 1 {
				compared = "first"
			} else if !x.Comparable {
				compared = "no"
			}
			rows = append(rows, []string{strconv.Itoa(x.Review), evidence, compared, strconv.Itoa(x.Source.Resources), strconv.Itoa(x.Source.DestinationOwned),
				strconv.Itoa(x.Source.Remaining), strconv.Itoa(x.Source.RetirementBlocked), strconv.Itoa(x.Gone), strconv.Itoa(x.Unseen), strconv.Itoa(x.Findings)})
		}
		d.Table("Source resources and findings in each review", []string{"Review", "Evidence", "Comparable with the one before", "Observed", "With a destination owner", "Still to move",
			"Held back from retirement", "Gone", "Not seen, without proof", "Findings"}, rows)
		if !d.HTML {
			fmt.Fprintln(d)
		}
	}
	var rows [][]string
	for _, state := range findingStates {
		var n [2]int
		for _, s := range p.States {
			if s.State == state && s.Side == "source" {
				n[0] = s.Count
			} else if s.State == state {
				n[1] = s.Count
			}
		}
		rows = append(rows, []string{document.Token(state), strconv.Itoa(n[0]), strconv.Itoa(n[1]), stateWords[state]})
	}
	d.Table("What became of each finding", []string{"Findings", "Source", "Destination", "Meaning"}, rows)
	after := 0
	for i := range p.Findings {
		if p.Findings[i].SourceGone {
			after++
		}
	}
	if after > 0 {
		d.Note(fmt.Sprintf("%s only because the mapped source resource is gone. That is expected if you retired it. The gates still count it.", plural(after, "finding exists", "findings exist")))
	}
}

func tracked(t Track) string {
	s := subject(t.Side, t.Node, t.Type) + ": " + document.Token(t.Reason) + fmt.Sprintf(", last reported in review %d", t.Last)
	if t.Confirmed > 0 {
		s += fmt.Sprintf(". Review %d showed that it was solved, but the evidence for that is missing now", t.Confirmed)
	}
	return s
}

// history lists what the evidence cannot explain. The rest is only counted.
func (p *Progress) history(d *document.Document) {
	var open []Track
	for _, t := range p.Findings {
		if t.State == FindingUnverified {
			open = append(open, t)
		}
	}
	document.Section(d, "No longer reported, but unverified", open, tracked)
	document.Section(d, "Resources that disappeared", p.Disappeared, func(x Disappearance) string {
		s := fmt.Sprintf("%s: %d %s", document.Token(x.Side), x.Count, document.Token(x.Type))
		if x.Proven {
			s += ", gone from a newer and complete scan"
		} else {
			s += ", not seen by a missing, old or incomplete scan. This does not show that anything was removed"
		}
		if x.Side == "source" {
			s += fmt.Sprintf(". Earlier, %d of %d had a destination owner", x.Replaced, x.Count)
		}
		return s
	})
}

var conditionText = map[string]string{
	"evidence_complete":    "The evidence is complete and current",
	"nothing_left_to_move": "Nothing is left to move",
}

// retirement lists what must hold first, and what a person has to find out.
func (r *Report) retirement(d *document.Document) {
	p := &r.Plan
	if len(p.Conditions) == 0 {
		return
	}
	d.Heading("Before the source can go")
	var rows [][]string
	for i, c := range p.Conditions {
		text := conditionText[c.Code]
		if text == "" {
			text = conditions[i-len(conditionText)].text
		}
		result := strings.ReplaceAll(c.Result, "_", " ")
		if c.Result == Unknown {
			result = "unknown, because evidence is missing"
		}
		rows = append(rows, []string{text, result, strconv.Itoa(c.Count)})
	}
	d.Table("Conditions for retiring the source", []string{"Condition", "Result", "Resources against it"}, rows)
	d.Note("These conditions are necessary, not sufficient. Nothing here permits a deletion.")
	if len(p.NotVisible) > 0 {
		d.Note("No scan or state shows this. Ask the owners:")
		if !d.HTML {
			fmt.Fprintln(d)
		}
		d.Bullets(len(p.NotVisible), func(i int) string {
			b := p.NotVisible[i]
			for _, known := range blindSpots {
				if known.code == b.Code {
					return fmt.Sprintf("%s: %s", plural(b.Count, "resource", "resources"), known.text)
				}
			}
			return ""
		})
	}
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
		evidence = document.Tokens(problems)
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
	unverified := "No previous assessment to compare with"
	if p := r.Progress; p != nil {
		hidden := 0
		for _, x := range p.Disappeared {
			if !x.Proven {
				hidden += x.Count
			}
		}
		unverified = "Nothing that an earlier review showed"
		if open := p.count(FindingUnverified); open+hidden > 0 {
			unverified = fmt.Sprintf("%s and %s of earlier reviews are missing now, and nothing proves why", plural(open, "finding", "findings"), plural(hidden, "resource", "resources"))
		}
	}
	conflicts := [2]int{}
	for _, i := range r.Conflicts.Items {
		if i.Side == "source" {
			conflicts[0]++
		} else {
			conflicts[1]++
		}
	}
	var reviewable []string
	open := len(p.Groups)
	for _, g := range p.Groups {
		switch g.Review {
		case GroupReviewable:
			reviewable = append(reviewable, strconv.Itoa(g.Group))
		case GroupFinished:
			open--
		}
	}
	groups := fmt.Sprintf("%d of %s", len(reviewable), plural(open, "open group", "open groups"))
	if n := len(reviewable); n > 0 {
		groups += ": " + strings.Join(reviewable[:min(n, 10)], ", ")
		if n > 10 {
			groups += fmt.Sprintf(" and %d more", n-10)
		}
	}
	return [][]string{
		{"What does the source still manage?", managed},
		{"What already has a destination owner?", strconv.Itoa(now.DestinationOwned) + " of " + plural(now.Resources, "resource", "resources")},
		{"What is shared?", plural(now.Shared, "source prerequisite", "source prerequisites") + " of several groups"},
		{"What blocks retirement of the source?", held},
		{"Which evidence is missing or old?", evidence},
		{"What changed since the previous assessment?", changed},
		{"What is still unverified?", unverified},
		{"What has conflicting owners?", fmt.Sprintf("%d in the source, %d in the destination", conflicts[0], conflicts[1])},
		{"Which groups have nothing that holds back a review?", groups},
		{"Which decisions expire soon?", fmt.Sprintf("%d within %d days; %d already expired", soon, ExpiryNotice, expired)},
		{"Which dependencies cross the boundary?", fmt.Sprintf("%d verified, %d inferred", crossings(p.VerifiedBoundary), crossings(p.InferredBoundary))},
	}
}

func (r *Report) findings(d *document.Document) {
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
	d.Table("Findings by side", []string{"Finding", "Source", "Destination"}, rows)
}

// order describes the candidate order. Verified and inferred dependencies
// never share a list.
func (r *Report) order(d *document.Document) {
	p := &r.Plan
	if len(p.Waves) > 0 {
		d.Heading("Candidate waves")
		about := "An order for reviewing what still has to move, prerequisites first. Only verified dependencies decide it. It is not an execution plan."
		if !p.EvidenceComplete {
			about += " Evidence is incomplete, so dependencies can be missing."
		}
		d.Paragraph(about)
		rows := make([][]string, 0, min(len(p.Waves), d.Items))
		for _, w := range p.Waves[:cap(rows)] {
			var types []string
			for _, t := range w.Types[:min(len(w.Types), 4)] {
				types = append(types, fmt.Sprintf("%d %s", t.Count, cmp.Or(document.Token(t.Type), "of unlisted types")))
			}
			if more := len(w.Types) - 4; more > 0 {
				types = append(types, plural(more, "more type", "more types"))
			}
			rows = append(rows, []string{strconv.Itoa(w.Wave), strconv.Itoa(w.Resources), strconv.Itoa(w.NeedsCoordination), strconv.Itoa(w.Unconfirmed), strings.Join(types, ", ")})
		}
		d.Table("Candidate waves", []string{"Wave", "Resources", "Need coordination", "Wave depends on a guess", "Types"}, rows)
		if more := len(p.Waves) - len(rows); more > 0 {
			d.Note(fmt.Sprintf("%d more waves in the JSON report.", more))
		}
	}
	if len(p.Waves) == 0 && p.Now.Resources > 0 && !p.EvidenceComplete {
		d.Heading("Candidate waves")
		d.Paragraph("Nothing that was observed still has to move. Evidence is incomplete, so resources can be missing.")
	}
	r.groups(d)
	document.Section(d, "Resources that move together", p.Together, func(t Together) string {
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
func (r *Report) groups(d *document.Document) {
	open := slices.Clone(r.Plan.Groups)
	all := len(open) + r.Plan.Finished
	if all == 0 {
		return
	}
	sorting.Func(open, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.Remaining, a.Remaining), cmp.Compare(a.Group, b.Group))
	})
	d.Heading("Independent groups")
	d.Paragraph(fmt.Sprintf("%s, of which %d still have something to move. No verified dependency leads from one to another.",
		plural(all, "group", "groups"), len(open)))
	if len(open) == 0 {
		return
	}
	d.Bullets(len(open), func(i int) string {
		g := open[i]
		s := fmt.Sprintf("group %d: %d of %s still to move, the last in wave %d. %s", g.Group, g.Remaining, plural(g.Resources, "resource", "resources"), g.LastWave, groupWords[g.Review])
		if g.InferredLinks > 0 {
			s += fmt.Sprintf(". Independence is not confirmed: %s", plural(g.InferredLinks, "inferred link to another part", "inferred links to other parts"))
		}
		return s
	})
}

var groupWords = map[string]string{
	GroupUnverified:   "Evidence about it, or about what it needs, is missing",
	GroupFindings:     "It, or something it needs, has open findings",
	GroupCoordination: "It needs coordination with others first",
	GroupReviewable:   "Nothing found that holds back a review",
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
	s := fmt.Sprintf("%s: %d from %s to %s %s", document.Token(b.Side), b.Count, cmp.Or(document.Token(b.From), "an unlisted type"), cmp.Or(document.Token(b.To), "an unlisted type"), kinds[b.Kind])
	if b.CrossAccount {
		s += ", in another account"
	}
	return s
}

func reason(r Reason) string { return fmt.Sprintf("%s: %d", document.Token(r.Reason), r.Count) }

func (r *Report) details(d *document.Document) {
	p := &r.Plan
	document.Section(d, "Dependencies to confirm (inferred)", p.Inferred, func(g Guess) string {
		return fmt.Sprintf("%s may need %s. If so, %s", subject("source", g.From, g.FromType), subject("source", g.To, g.ToType), effects[g.Effect])
	})
	if p.Omitted > 0 {
		d.Note(fmt.Sprintf("%d more would also change the order, but no report lists them. Review a smaller scope to see them.", p.Omitted))
	}
	document.Section(d, "Other inferred dependencies", p.Idle, func(t TypePairs) string {
		return fmt.Sprintf("%d from %s to %s. They would not change the order", t.Count, cmp.Or(document.Token(t.From), "an unlisted type"), cmp.Or(document.Token(t.To), "an unlisted type"))
	})
	document.Section(d, "Dependencies across the boundary (verified)", p.VerifiedBoundary, boundary)
	document.Section(d, "Dependencies across the boundary (inferred)", p.InferredBoundary, boundary)
	document.Section(d, "Manual coordination", p.Coordination, reason)
	if p.Now.Resources > 0 {
		d.Heading("What holds back retirement")
		d.Paragraph("Retire consumers before what they need. A resource that is not held back still needs a person to check traffic, data and users that these files do not show.")
		if len(p.Retirement) > 0 {
			d.Bullets(len(p.Retirement), func(i int) string { return reason(p.Retirement[i]) })
		}
	}
	if p.Ownership != nil {
		document.Section(d, "Ownership changes", *p.Ownership, func(t Transfer) string {
			s := fmt.Sprintf("%s: %s to %s", subject(t.Side, t.Node, t.Type), document.Token(t.Before), document.Token(t.After))
			if t.Before == t.After {
				s += ", through another state or AWS owner"
			}
			return s
		})
	}
	document.Section(d, "Reasons in the plan", p.Explanations, func(e Explanation) string {
		return document.Token(e.Code) + ". " + e.Meaning + " " + e.Action
	})
	document.Section(d, "Missing, old or lapsing evidence", r.Explanations, func(e Explanation) string {
		where := document.Token(e.Code)
		if len(e.Sides) > 0 {
			where = document.Tokens(e.Sides) + ": " + where
		}
		return where + ". " + e.Meaning + " " + e.Action
	})
	if r.Progress != nil {
		r.Progress.history(d)
	}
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
	document.Section(d, "Recorded decisions", r.Decisions, func(e Decision) string {
		line := fmt.Sprintf("%s: %s, %s", subject(e.Side, e.Node, e.Type), document.Token(e.Classification), document.Token(e.Status))
		if e.ExpiresSoon {
			line += fmt.Sprintf(", expires within %d days", ExpiryNotice)
		}
		return line
	})
	document.Section(d, "Incomplete evidence", r.Evidence.Incomplete, func(g Gap) string {
		return fmt.Sprintf("%s: %s (%d nodes)", document.Token(g.Side), document.Token(g.Reason), g.Nodes)
	})
	document.Section(d, "Coverage gaps", r.Evidence.Coverage, func(c Coverage) string {
		return fmt.Sprintf("%s %s: %s", document.Token(c.Side), document.Token(c.Type), document.Token(c.Status))
	})
	document.Section(d, "Evidence age", r.Evidence.Freshness, func(f Freshness) string {
		return fmt.Sprintf("%s %s: %d %s", document.Token(f.Side), document.Token(f.Role), f.Count, document.Token(f.Status))
	})
	document.Section(d, "Changes", r.Changes, func(c Change) string {
		return fmt.Sprintf("%s: %s (%d)", document.Token(c.Side), document.Token(c.Kind), c.Count)
	})
	document.Section(d, "Limits", r.Limits, func(c Change) string {
		return fmt.Sprintf("%s: %s (%d)", document.Token(c.Side), document.Token(c.Kind), c.Count)
	})
	r.legend(d)
	r.counts(d)
	if len(r.NotSupplied) > 0 {
		d.Note(fmt.Sprintf("Not supplied: %s. A side needs bindings or workspaces, never both.", document.Tokens(r.NotSupplied)))
	}
}

func (r *Report) counts(d *document.Document) {
	if len(r.Counts) == 0 {
		return
	}
	const title = "Counts by side, service and reason"
	if d.HTML {
		d.Heading(title)
	} else {
		fmt.Fprintf(d, "\n<details><summary>%s</summary>\n\n", title)
	}
	rows := make([][]string, 0, min(len(r.Counts), maxCounts))
	for _, c := range r.Counts[:cap(rows)] {
		rows = append(rows, []string{document.Token(c.Side), document.Token(c.Service), document.Token(c.Reason), strconv.Itoa(c.Count)})
	}
	d.Table(title, []string{"Side", "Service", "Reason", "Count"}, rows)
	if more := len(r.Counts) - maxCounts; more > 0 {
		d.Note(fmt.Sprintf("%d more rows in the JSON report.", more))
	}
	if !d.HTML {
		fmt.Fprint(d, "\n</details>\n")
	}
}

// legend explains only the terms that this report uses.
func (r *Report) legend(d *document.Document) {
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
	document.Section(d, "How to read this", lines, func(line string) string { return line })
}

func subject(side string, node int, kind string) string {
	s := document.Token(side)
	if node != 0 {
		s += " node " + strconv.Itoa(node)
	}
	if kind != "" {
		s += " " + document.Token(kind)
	}
	return s
}

func (b *Bucket) list(d *document.Document, title string) {
	document.Section(d, title, b.Items, func(i Item) string {
		s := subject(i.Side, i.Node, i.Type)
		if len(i.Reasons) > 0 {
			s += ": " + document.Tokens(i.Reasons)
		}
		if i.Findings > 1 {
			s += fmt.Sprintf(" (%d findings)", i.Findings)
		}
		return s
	})
}
