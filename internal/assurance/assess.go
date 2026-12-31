// SPDX-License-Identifier: Apache-2.0

// Package assurance condenses a bilateral migration review into a redacted
// verdict. Reports carry only catalog types, reason codes and node numbers
// local to one side. They never carry identities, labels, paths or timestamps.
package assurance

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/chenrui333/terraformer/internal/sorting"
)

const (
	Blocked    = "blocked"
	Incomplete = "incomplete"
	Review     = "review" // nothing found that prevents a human review

	None        = "none"
	Changed     = "changed"
	Unknown     = "unknown"
	NotCompared = "not_compared"
)

// Input holds a current bilateral review with identities. Identities join the
// two reviews and name the types of context nodes; they are never copied out.
type Input struct {
	Current     migration.Report
	Indexed     *migration.PrivateReview // the current review, to compare it
	Previous    *migration.Report        // nil when no earlier review was supplied
	Progress    migration.Progress       // previous to current, with identities
	Sequence    migration.Sequence       // of the current review
	Before      migration.Sequence       // of the previous review, if any
	Supplied    [2]map[string]bool       // every scope of an inventory on each side
	History     *Series                  // all earlier reviews, or nil
	Inventories []Inventory
	NotSupplied []string // manifest keys
	AsOf        time.Time
	MaxAge      time.Duration // zero skips freshness
	Gates       []string
	Resources   bool // list each source resource

	found      *[2]findings
	tracked    *Progress
	tracks     func() []Track
	difference *difference
}

// Order adds the current review to the series, with a proposed order and all
// that changed. Assess needs it for its plan and its progress.
func (in *Input) Order() error {
	old := 0
	for _, f := range freshness(*in) {
		if in.wrongAge(f) {
			old += f.Count
		}
	}
	review := migration.PrivateReview{Report: in.Current}
	if in.Indexed != nil {
		review = *in.Indexed
	}
	if in.History == nil {
		// There is nothing to follow, and only a page lists the findings of a
		// single review. A large review has more than a million.
		now, err := derive(review)
		if err != nil {
			return fmt.Errorf("current review: %w", err)
		}
		in.Sequence, in.found = now.sequence, now.found
		supplied := in.Supplied
		in.tracks = func() []Track {
			s := NewSeries()
			_ = s.add(now, supplied, old > 0) // Only a comparison can fail.
			return s.Progress(false).Findings
		}
		return nil
	}
	if err := in.History.Add(review, in.Supplied, old > 0); err != nil {
		return fmt.Errorf("current review: %w", err)
	}
	s := in.History
	in.Sequence, in.found, in.tracked = s.last.sequence, s.last.found, s.Progress(false)
	in.tracks = func() []Track { return in.tracked.Findings }
	if in.Previous = s.latest.earlier; in.Previous != nil {
		in.Progress, in.Before, in.difference = s.latest.progress, *s.latest.sequence, s.latest.difference
	}
	return nil
}

// wrongAge reports evidence that supports no conclusion. Without a maximum age,
// only a time after as-of is wrong by itself.
func (in *Input) wrongAge(f Freshness) bool {
	return f.Status != "fresh" && (in.MaxAge > 0 || f.Status == "contradictory")
}

type Inventory struct {
	Side      string
	Context   bool
	Completed time.Time // zero for snapshots without provenance
}

type Report struct {
	Version   int    `json:"version"`
	Readiness string `json:"readiness"`
	Change    string `json:"change"`
	Gates     []Gate `json:"gates"`

	ManualReview Bucket `json:"proceed_to_manual_review"`
	Blockers     Bucket `json:"blockers"`
	// Nil unless a previous review was compared. An unconfirmed resolution is
	// a former blocker that lacks the evidence to be called resolved.
	New         *Bucket `json:"new_blockers"`
	Recurring   *Bucket `json:"recurring_blockers"`
	Resolved    *Bucket `json:"resolved_blockers"`
	Unconfirmed *Bucket `json:"unconfirmed_resolutions"`

	Missing   Bucket     `json:"missing_dependencies"`
	Shared    Bucket     `json:"shared_dependencies"`
	Conflicts Bucket     `json:"ownership_conflicts"`
	Decisions []Decision `json:"decisions"`
	Evidence  Evidence   `json:"evidence"`

	Changes []Change `json:"changes"`
	// Reasons why finding nothing would prove nothing.
	Limits      []Change `json:"limits"`
	Counts      []Count  `json:"counts"`
	NotSupplied []string `json:"not_supplied"`
	// Plain words for missing evidence, its age and decisions that lapse.
	Explanations []Explanation `json:"explanations"`
	Plan         Plan          `json:"plan"`
	Progress     *Progress     `json:"progress"` // nil unless a previous review was compared

	outdated   int  // inventories from the wrong time, which support no conclusion
	comparable bool // a comparison could have shown any new finding
	measurable bool // and the counts of both reviews rest on the same evidence
	current    *migration.Report
	steps      []migration.Step
	lost       migration.Lost
	tracks     func() []Track // nil without an order
}

type Bucket struct {
	Count int    `json:"count"`
	Items []Item `json:"items"`
}

//go:noinline
func (b *Bucket) add(i Item) {
	b.Items = append(b.Items, i)
	b.Count++
}

// Item without a node describes a finding about the whole side, or a resource
// that the current review no longer contains.
type Item struct {
	Side    string   `json:"side"`
	Node    int      `json:"node,omitempty"`
	Type    string   `json:"type,omitempty"`
	Service string   `json:"service,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
	// Findings behind an item that has no node of its own.
	Findings int `json:"findings,omitempty"`
}

type Decision struct {
	Side           string `json:"side"`
	Node           int    `json:"node,omitempty"`
	Type           string `json:"type,omitempty"`
	Service        string `json:"service,omitempty"`
	Classification string `json:"classification"`
	Status         string `json:"status"`
	// An active decision that expires within ExpiryNotice days.
	ExpiresSoon bool `json:"expires_soon,omitempty"`
}

type Evidence struct {
	Incomplete []Gap       `json:"incomplete"`
	Coverage   []Coverage  `json:"coverage"`
	Freshness  []Freshness `json:"freshness"` // empty unless a maximum age applies
}

type Gap struct {
	Side   string `json:"side"`
	Reason string `json:"reason"`
	Nodes  int    `json:"nodes"`
}

type Coverage struct {
	Side    string `json:"side"`
	Type    string `json:"type"`
	Service string `json:"service"`
	Status  string `json:"status"`
}

// Freshness counts inventories by fresh, stale, unverified or contradictory
// completion times.
type Freshness struct {
	Side   string `json:"side"`
	Role   string `json:"role"`
	Status string `json:"status"`
	Count  int    `json:"count"`
}

type Change struct {
	Side  string `json:"side"`
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type Count struct {
	Side    string `json:"side"`
	Service string `json:"service"`
	Reason  string `json:"reason"`
	Count   int    `json:"count"`
}

type side struct {
	name   string
	report *migration.Report
	// Findings that no resource under review carries, such as state for an
	// object that discovery did not observe, or a cycle among context nodes.
	unattributed []string
}

func sides(r *migration.Report) [2]side {
	s := [2]side{{name: "source", report: r}, {name: "destination", report: r.Destination}}
	var carried [2]map[string]bool
	for i := range s {
		carried[i] = make(map[string]bool)
		for _, n := range s[i].report.Nodes {
			for _, reason := range n.Reasons {
				if n.Item != 0 {
					carried[i][reason] = true
				}
			}
		}
	}
	for i := range s {
		for _, reason := range s[i].report.Reasons {
			// The outer report repeats destination and policy outcomes, and
			// owns comparison findings for unpaired destination items.
			if carried[i][reason] || !migration.Blocks(reason) || strings.HasPrefix(reason, "policy_") ||
				strings.HasPrefix(reason, "destination_") || reason == "source_review_required" ||
				i == 0 && (reason == "unresolved_identity" && carried[1][reason] ||
					reason == "configuration_drift" && carried[1]["unexpected_destination"]) {
				continue
			}
			s[i].unattributed = append(s[i].unattributed, reason)
		}
		slices.Sort(s[i].unattributed)
	}
	return s
}

// blocks leaves out active decisions. They are verified and unexpired, so a
// person only has to confirm them. Other findings on the same resource, and
// decisions in any other status, still block.
//
//go:noinline
func blocks(reason string) bool {
	return reason != "policy_active" && migration.Blocks(reason)
}

//go:noinline
func blocked(n *migration.Node) bool {
	return n.Blocked && slices.ContainsFunc(n.Reasons, blocks)
}

// describe trusts only catalog types: a link may name any type at all.
func describe(n *migration.Node) (kind, service string) {
	kind = n.Type
	if kind == "" {
		if parts := strings.Split(n.Key, "/"); len(parts) == 5 {
			kind = parts[3]
		}
	}
	spec, ok := inventory.Lookup(kind)
	if !ok {
		return "", ""
	}
	return kind, spec.Service
}

//go:noinline
func item(side string, n *migration.Node, reasons []string) Item {
	kind, service := describe(n)
	return Item{Side: side, Node: n.Number, Type: kind, Service: service, Reasons: reasons}
}

func pick(reasons []string, keep func(string) bool) []string {
	var kept []string
	for _, reason := range reasons {
		if keep(reason) {
			kept = append(kept, reason)
		}
	}
	return kept
}

func conflict(reason string) bool {
	switch reason {
	case "duplicate_ownership", "cross_state_conflict", "other_side_owner", "state_only":
		return true
	}
	return false
}

const (
	stateLost = "state_no_longer_supplied"
	scanLost  = "scan_no_longer_supplied"
	nameless  = "owner_without_lineage"
)

func newBucket() Bucket { return Bucket{Items: []Item{}} }

// Assess never removes a finding: every blocker in the review stays listed,
// whatever the comparison or the freshness check concludes.
func Assess(in Input) Report {
	r := Report{
		Version: 1, Readiness: Review, Change: NotCompared, Gates: []Gate{},
		ManualReview: newBucket(), Blockers: newBucket(), Missing: newBucket(), Shared: newBucket(), Conflicts: newBucket(),
		Decisions: []Decision{}, Changes: []Change{}, Limits: []Change{}, Counts: []Count{}, NotSupplied: []string{}, Explanations: []Explanation{},
		Evidence: Evidence{Incomplete: []Gap{}, Coverage: []Coverage{}, Freshness: []Freshness{}},
	}
	r.NotSupplied = append(r.NotSupplied, in.NotSupplied...)
	current := sides(&in.Current)
	if in.found == nil {
		found := collect(current)
		in.found = &found
	}
	found := in.found
	counts := make(map[Count]int)
	limits := make(map[Change]int)
	for i := range current {
		r.addSide(&current[i], i == 1, counts)
		if n := r.addWide(&current[i], &found[i]); n > 0 {
			limits[Change{Side: current[i].name, Kind: "state_only_without_coverage"}] = n
		}
	}
	for i := range current {
		// No row has to match such a claim, so the rows cannot show them all.
		if o := current[i].report.Observation; o != nil && o.Unresolved > 0 {
			limits[Change{Side: current[i].name, Kind: "unresolved_state_claims"}] = o.Unresolved
		}
	}
	for _, f := range freshness(in) {
		if in.wrongAge(f) {
			limits[Change{Side: f.Side, Kind: f.Status + "_" + f.Role}] = f.Count
			r.outdated += f.Count
		}
	}
	for k, n := range counts {
		k.Count = n
		r.Counts = append(r.Counts, k)
	}
	sorting.Func(r.Counts, func(a, b Count) int {
		return cmp.Or(-cmp.Compare(a.Side, b.Side), cmp.Compare(a.Service, b.Service), cmp.Compare(a.Reason, b.Reason))
	})
	for i := range current {
		if in.Progress.Lost.States[i] {
			r.Evidence.Incomplete = append(r.Evidence.Incomplete, Gap{current[i].name, stateLost, len(in.Progress.Lost.Owners[i])})
			limits[Change{Side: current[i].name, Kind: stateLost}] = max(1, len(in.Progress.Lost.Owners[i]))
		}
		if n := in.Progress.Lost.Scans[i]; n > 0 {
			r.Evidence.Incomplete = append(r.Evidence.Incomplete, Gap{current[i].name, scanLost, 0})
			limits[Change{Side: current[i].name, Kind: scanLost}] = n
		}
		if in.Progress.Lost.Nameless[i] {
			r.Evidence.Incomplete = append(r.Evidence.Incomplete, Gap{current[i].name, nameless, 0})
			limits[Change{Side: current[i].name, Kind: nameless}] = 1
		}
	}
	r.addDecisions(&in.Current, current, in.AsOf)
	if in.Current.ExitCode == 3 && len(r.Evidence.Incomplete) == 0 {
		r.Evidence.Incomplete = append(r.Evidence.Incomplete, Gap{Side: "source", Reason: "unclassified"})
	}
	if in.MaxAge > 0 {
		r.Evidence.Freshness = freshness(in)
	}
	switch {
	case in.Current.ExitCode == 3 || r.outdated > 0 || in.Progress.Lost.Incomplete():
		r.Readiness = Incomplete
	// Without an active decision to explain it, trust the review's outcome.
	case r.Blockers.Count > 0 || in.Current.ExitCode != 0 && !slices.ContainsFunc(r.Decisions, func(d Decision) bool { return d.Status == "active" }):
		r.Readiness = Blocked
	}
	if in.Previous != nil {
		r.compare(in, limits)
		r.Progress = in.tracked
	}
	r.tracks = in.tracks
	r.Limits = ordered(limits)
	r.explain(in)
	r.sequence(&in)
	r.evaluate(in, current)
	r.current, r.steps, r.lost = &in.Current, in.Sequence.Steps, in.Progress.Lost
	return r
}

func (r *Report) addSide(s *side, destination bool, counts map[Count]int) {
	gaps := make(map[string]int)
	for i := range s.report.Nodes {
		n := &s.report.Nodes[i]
		_, service := describe(n)
		for _, reason := range n.Reasons {
			counts[Count{Side: s.name, Service: cmp.Or(service, "unknown"), Reason: reason}]++
			// Declarations are counted below, matched to a node or not.
			if migration.MissingEvidence(reason) && !strings.HasPrefix(reason, "policy_") {
				gaps[reason]++
			}
		}
		if n.Dependents > 1 {
			r.Shared.add(item(s.name, n, []string{"shared"}))
		}
		if n.Item == 0 {
			// The unresolved prerequisite itself. Its consumers are blockers.
			if slices.Contains(n.Reasons, "missing_dependency") {
				r.Missing.add(item(s.name, n, []string{"missing_dependency"}))
			}
			continue
		}
		if blocked(n) {
			r.Blockers.add(item(s.name, n, pick(n.Reasons, blocks)))
		} else {
			r.ManualReview.add(item(s.name, n, n.Reasons))
		}
		if found := pick(n.Reasons, conflict); len(found) > 0 {
			r.Conflicts.add(item(s.name, n, found))
		}
	}
	for _, reason := range s.unattributed {
		if _, counted := gaps[reason]; counted {
			continue // on context nodes only
		}
		counts[Count{Side: s.name, Service: "unattributed", Reason: reason}]++
		if migration.MissingEvidence(reason) {
			gaps[reason] = 0
		}
	}
	for reason, n := range gaps {
		r.Evidence.Incomplete = append(r.Evidence.Incomplete, Gap{s.name, reason, n})
	}
	for _, c := range s.report.Coverage {
		status := c.Source
		if destination {
			status = c.Destination
		}
		if status != inventory.Complete {
			spec, _ := inventory.Lookup(c.Type)
			r.Evidence.Coverage = append(r.Evidence.Coverage, Coverage{s.name, c.Type, spec.Service, status})
		}
	}
}

// addWide lists blockers that no resource under review carries. It returns how
// many state-only findings are not conflicts, because no complete scan looked
// for their objects.
func (r *Report) addWide(s *side, f *findings) int {
	primary := make(map[string]bool)
	primaryKeys(s.report.Nodes, primary)
	counts, unseen := wide(compareFindings(&findings{}, f, primary).total, primary), 0
	for _, reason := range sideBlockers(counts) {
		i := Item{Side: s.name, Reasons: []string{reason}, Findings: counts[reason]}
		r.Blockers.add(i)
		if !conflict(reason) {
			continue
		}
		if reason == "state_only" {
			unseen = min(f.unseen(s), i.Findings)
			i.Findings -= unseen
		}
		if i.Findings > 0 {
			r.Conflicts.add(i)
		}
	}
	return unseen
}

// unseen counts state-only claims that missing coverage could explain. The
// review marks each with a second claim for the same subject.
func (f *findings) unseen(s *side) int {
	if f.claims == nil {
		if slices.Contains(s.report.Reasons, "insufficient_discovery") {
			return 1 // an unknown number, counted once
		}
		return 0
	}
	n := 0
	for c := range f.claims {
		if c.reason == "state_only" {
			if _, ok := f.claims[finding{scope{c.key, "insufficient_discovery"}, c.detail}]; ok {
				n++
			}
		}
	}
	return n
}

func (r *Report) addDecisions(report *migration.Report, current [2]side, asOf time.Time) {
	gaps := make(map[Gap]int)
	// The day that a decision must still cover not to expire soon.
	notice := asOf.UTC().AddDate(0, 0, ExpiryNotice).Format(time.DateOnly)
	for _, d := range report.Decisions {
		row := Decision{Side: d.Side, Node: d.Node, Classification: d.Classification, Status: d.Status}
		row.ExpiresSoon = d.Status == "active" && d.Expires != "" && d.Expires < notice
		nodes := current[0].report.Nodes
		if d.Side == "destination" {
			nodes = current[1].report.Nodes
		}
		if d.Node != 0 {
			row.Type, row.Service = describe(&nodes[d.Node-1])
		}
		r.Decisions = append(r.Decisions, row)
		if reason := "policy_" + d.Status; migration.MissingEvidence(reason) {
			gap := Gap{Side: d.Side, Reason: reason}
			if d.Node == 0 {
				gaps[gap] += 0
			} else {
				gaps[gap]++
			}
		}
	}
	for gap, n := range gaps {
		gap.Nodes = n
		r.Evidence.Incomplete = append(r.Evidence.Incomplete, gap)
	}
	sorting.Func(r.Evidence.Incomplete, func(a, b Gap) int {
		return cmp.Or(-cmp.Compare(a.Side, b.Side), cmp.Compare(a.Reason, b.Reason))
	})
}

// freshness classifies completion times. Nothing is stale without a limit.
func freshness(in Input) []Freshness {
	counts := make(map[Freshness]int)
	for _, i := range in.Inventories {
		f := Freshness{Side: i.Side, Role: "inventory", Status: "fresh"}
		if i.Context {
			f.Role = "context"
		}
		switch {
		case i.Completed.IsZero():
			f.Status = "unverified"
		case i.Completed.After(in.AsOf):
			f.Status = "contradictory"
		case in.MaxAge > 0 && in.AsOf.Sub(i.Completed) > in.MaxAge:
			f.Status = "stale"
		}
		counts[f]++
	}
	list := make([]Freshness, 0, len(counts))
	for f, n := range counts {
		f.Count = n
		list = append(list, f)
	}
	sorting.Func(list, func(a, b Freshness) int {
		return cmp.Or(-cmp.Compare(a.Side, b.Side), -cmp.Compare(a.Role, b.Role), cmp.Compare(a.Status, b.Status))
	})
	return list
}

func (r *Report) aged(statuses ...string) int {
	total := 0
	for _, f := range r.Evidence.Freshness {
		if slices.Contains(statuses, f.Status) {
			total += f.Count
		}
	}
	return total
}
