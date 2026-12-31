// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// scope is a resource key, or "" for a finding about the whole side.
type scope struct{ key, reason string }

// finding separates problems that share a resource and a reason code, such as
// drift in two fields or a second owner.
type finding struct {
	scope
	detail string
}

func (f finding) compare(other finding) int {
	return cmp.Or(strings.Compare(f.key, other.key), strings.Compare(f.reason, other.reason), strings.Compare(f.detail, other.detail))
}

// findings is one side of a review. All identities in it stay private.
type findings struct {
	// Sorted and unique once collected. Large reviews have several per resource.
	exact []finding
	// Scopes with an unknown number of findings, in reviews without claims.
	vague map[scope]bool
	// Scopes with a claim that cannot be verified as the same finding later.
	unverified map[scope]bool
	// Scopes with a finding that exact might not list, or without a resource.
	other map[scope]bool
	// Details of claims by subject. Nil if the review did not record them.
	claims map[finding]string
}

//go:noinline
func (f *findings) add(key, reason, detail string) {
	f.exact = append(f.exact, finding{scope{key, reason}, detail})
	if key == "" {
		f.other[scope{key, reason}] = true
	}
}

func (f *findings) blur(key, reason string) {
	f.vague[scope{key, reason}] = true
	f.other[scope{key, reason}] = true
}

// any reports whether a scope has any finding at all.
func (f *findings) any(at scope) bool {
	if f.other[at] {
		return true
	}
	i, _ := slices.BinarySearchFunc(f.exact, finding{scope: at}, finding.compare)
	return i < len(f.exact) && f.exact[i].scope == at
}

// contextFinding selects reasons that fail a review even if only context
// resources carry them.
func contextFinding(reason string) bool {
	switch reason {
	case "blocked_dependency", "cycle", "missing_dependency", "inferred_dependency":
		return true
	}
	return false
}

type position struct {
	kind string
	item int
}

// byItem finds the resources that a side has under review.
//
//go:noinline
func byItem(r *migration.Report) map[position]*migration.Node {
	items := make(map[position]*migration.Node, len(r.Nodes))
	for i := range r.Nodes {
		if n := &r.Nodes[i]; n.Item != 0 {
			items[position{n.Type, n.Item}] = n
		}
	}
	return items
}

// collect expects both sides of one review.
func collect(review [2]side) [2]findings {
	var result [2]findings
	var numbers [2]map[int]*migration.Node
	var positions [2]map[position]*migration.Node
	for i, s := range review {
		numbers[i] = make(map[int]*migration.Node, len(s.report.Nodes))
		positions[i] = byItem(s.report)
		for j := range s.report.Nodes {
			n := &s.report.Nodes[j]
			numbers[i][n.Number] = n
		}
	}
	for i, s := range review {
		f := &result[i]
		reasons := 0
		for j := range s.report.Nodes {
			reasons += len(s.report.Nodes[j].Reasons)
		}
		*f = findings{exact: make([]finding, 0, reasons), vague: map[scope]bool{}, unverified: map[scope]bool{}, other: map[scope]bool{}}
		lineages := func(o *migration.Observation, states []int, n *migration.Node, reason string) {
			for _, state := range states {
				if o == nil || state < 1 || state > len(o.Lineages) || o.Lineages[state-1] == "" {
					f.blur(n.Key, reason)
				} else {
					f.add(n.Key, reason, o.Lineages[state-1])
				}
			}
		}
		for j := range s.report.Nodes {
			n := &s.report.Nodes[j]
			for _, reason := range n.Reasons {
				if !blocks(reason) || strings.HasPrefix(reason, "policy_") || n.Item == 0 && !contextFinding(reason) {
					continue
				}
				f.add(n.Key, reason, "")
				if conflict(reason) {
					lineages(s.report.Observation, n.States, n, reason)
					lineages(review[1-i].report.Observation, n.OtherStates, n, reason)
				}
			}
		}
		for _, e := range s.report.Edges {
			from, to := numbers[i][e.From], numbers[i][e.To]
			if from == nil || to == nil {
				continue
			}
			for _, reason := range from.Reasons {
				switch {
				case reason == "missing_dependency" && slices.Contains(to.Reasons, reason),
					reason == "inferred_dependency" && e.Inferred,
					reason == "blocked_dependency" && slices.ContainsFunc(to.Reasons, func(r string) bool {
						return blocks(r) && !strings.HasPrefix(r, "policy_")
					}):
					f.add(from.Key, reason, to.Key)
				}
			}
		}
		if o := s.report.Observation; o != nil && o.Claims != nil {
			f.claims = make(map[finding]string, len(o.Claims))
			for _, c := range o.Claims {
				key := ""
				if n := numbers[i][c.Node]; n != nil {
					key = n.Key
				}
				if c.Detail == "" {
					f.unverified[scope{key, c.Reason}] = true
				}
				f.other[scope{key, c.Reason}] = true
				f.claims[finding{scope{key, c.Reason}, c.Subject}] = c.Detail
			}
		}
		for _, reason := range s.unattributed {
			at := scope{"", reason}
			switch {
			case f.other[at] || contextFinding(reason) || reason == "ownership_review": // identified above or below
			case f.claims == nil && reason != "no_observations" && reason != "state_not_supplied":
				f.blur("", reason) // an unknown number of findings
			default:
				f.add("", reason, "")
			}
		}
		if f.claims == nil {
			for _, reason := range s.report.Reasons {
				f.other[scope{"", reason}] = true
			}
		}
	}
	// The outer report owns comparison findings for both sides.
	for _, c := range review[0].report.Changes {
		ends := [2]*migration.Node{positions[0][position{c.Type, c.Left}], positions[1][position{c.Type, c.Right}]}
		for i, n := range ends {
			reason := c.Reason(i == 1)
			if n == nil || reason == "" {
				continue
			}
			partner := ""
			if other := ends[1-i]; other != nil {
				partner = other.Key
			}
			result[i].add(n.Key, reason, c.Field+"\x00"+partner)
		}
	}
	for _, m := range review[0].report.Matches {
		left, right := positions[0][position{m.Type, m.Left}], positions[1][position{m.Type, m.Right}]
		if left != nil && right != nil && (left.Ownership != "account" || right.Ownership != "account") {
			result[0].add("", "ownership_review", left.Key+"\x00"+right.Key)
		}
	}
	for _, d := range review[0].report.Decisions {
		i := 0
		if d.Side == "destination" {
			i = 1
		}
		if d.Status == "active" {
			continue
		}
		key, detail := "", d.Classification+"\x00"+d.Fingerprint
		if n := numbers[i][d.Node]; n != nil {
			key, detail = n.Key, d.Classification
		}
		result[i].add(key, "policy_"+d.Status, detail)
	}
	for i := range result {
		sorting.Func(result[i].exact, finding.compare)
		result[i].exact = slices.Compact(result[i].exact)
	}
	return result
}

// history counts what one side gained and lost since the previous review.
type history struct {
	gained, lost map[scope]int
	// All present findings, except those of resources under review.
	total map[scope]int
	// Scopes whose findings exist in both reviews but may not be the same.
	unmatched map[scope]bool
	details   int // claims that differ
}

func compareFindings(before, now *findings, primary map[string]bool) history {
	h := history{gained: map[scope]int{}, lost: map[scope]int{}, total: map[scope]int{}, unmatched: map[scope]bool{}}
	// move records a finding that only one review identifies. The other may
	// still contain it, if either holds findings in this scope that cannot be
	// identified. That is uncertainty, never a definite difference.
	move := func(count map[scope]int, at scope, self, other *findings, claim bool) {
		if other.any(at) && (self.vague[at] || other.vague[at] || self.unverified[at] || other.unverified[at] || claim && other.claims == nil) {
			h.unmatched[at] = true
			return
		}
		count[at]++
		if claim {
			h.details++
		}
	}
	count := func(at scope) {
		if !primary[at.key] {
			h.total[at]++
		}
	}
	for x, y := before.exact, now.exact; len(x)+len(y) > 0; {
		order := 0
		switch {
		case len(x) == 0:
			order = 1
		case len(y) == 0:
			order = -1
		default:
			order = x[0].compare(y[0])
		}
		if order < 0 {
			move(h.lost, x[0].scope, before, now, false)
		} else {
			count(y[0].scope)
			if order > 0 {
				move(h.gained, y[0].scope, now, before, false)
			}
			y = y[1:]
		}
		if order <= 0 {
			x = x[1:]
		}
	}
	for f, detail := range now.claims {
		count(f.scope)
		if old, ok := before.claims[f]; !ok {
			move(h.gained, f.scope, now, before, true)
		} else if old != detail || detail == "" {
			h.unmatched[f.scope] = true
			if old != "" && detail != "" {
				h.details++
			}
		}
	}
	for f := range before.claims {
		if _, ok := now.claims[f]; !ok {
			move(h.lost, f.scope, before, now, true)
		}
	}
	if before.claims == nil || now.claims == nil {
		h.details = 0 // recording claims is not a change by itself
	}
	for at := range now.vague {
		count(at)
		move(h.gained, at, now, before, false)
	}
	for at := range before.vague {
		move(h.lost, at, before, now, false)
	}
	return h
}

// wide sums by reason what belongs to the side itself or to context resources,
// rather than to a resource under review. A context resource counts once.
//
//go:noinline
func wide(counts map[scope]int, primary map[string]bool) map[string]int {
	sum := make(map[string]int)
	for at, n := range counts {
		if primary[at.key] {
			continue
		}
		if contextFinding(at.reason) {
			n = 1
		}
		sum[at.reason] += n
	}
	return sum
}

func primaryKeys(nodes []migration.Node, set map[string]bool) {
	for i := range nodes {
		if nodes[i].Item != 0 {
			set[nodes[i].Key] = true
		}
	}
}

// sideBlockers lists findings that hold back a side without a resource.
func sideBlockers(counts map[string]int) []string {
	var reasons []string
	for _, reason := range slices.Sorted(maps.Keys(counts)) {
		if blocks(reason) && !migration.MissingEvidence(reason) {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

// blockerEvent marks events that the blocker buckets replace. Unlike the
// buckets, these events also count active decisions as blockers.
func blockerEvent(kind string) bool {
	return kind == "new_blocker" || kind == "recurring_blocker" || kind == "blocker_resolved"
}

// sideReason returns only known codes, because nothing constrains the text of
// a previous file.
func sideReason(reason string) []string {
	for _, known := range []string{"blocked_dependency", "cycle", "ownership_review", "state_only", "unsupported"} {
		if reason == known {
			return []string{known}
		}
	}
	return nil
}

// difference is what one review shows about the findings of the one before it.
type difference struct {
	added, recurring, resolved, unconfirmed Bucket
	changes, limits                         map[Change]int
	changed, insufficient                   bool // definitely, or not known
	comparable                              bool // could have shown any new finding
	measurable                              bool // both counts rest on the same evidence
}

// compareReviews joins findings by identity. Text from the earlier review is
// compared but never copied out. Without a judge, nothing is solved. An event
// cannot say it, because migration-diff counts active decisions as blockers.
func compareReviews(earlier, later *migration.Report, before, now *[2]findings, progress *migration.Progress, judge *migration.Settled, outdated bool) *difference {
	d := &difference{added: newBucket(), recurring: newBucket(), resolved: newBucket(), unconfirmed: newBucket(), changes: map[Change]int{}, limits: map[Change]int{}}
	for _, e := range progress.Events {
		switch {
		// A recurring gap is no obstacle to comparing blockers.
		case e.Insufficient() && e.Kind != "incomplete_review":
			d.limits[Change{Side: e.Side, Kind: e.Kind}]++
		case !blockerEvent(e.Kind):
			d.changes[Change{Side: e.Side, Kind: e.Kind}]++
		}
		d.changed = d.changed || e.Changed()
		d.insufficient = d.insufficient || e.Insufficient()
	}
	current, previous := sides(later), sides(earlier)
	for i := range current {
		name, nodes, oldNodes := current[i].name, current[i].report.Nodes, previous[i].report.Nodes
		former, primary := make(map[string]*migration.Node), make(map[string]bool)
		primaryKeys(nodes, primary)
		primaryKeys(oldNodes, primary)
		h := compareFindings(&before[i], &now[i], primary)
		if n := max(omitted(current[i]), omitted(previous[i])); n > 0 {
			d.limits[Change{Side: name, Kind: "too_many_findings"}] = n
		}
		for j := range oldNodes {
			if n := &oldNodes[j]; n.Item != 0 && blocked(n) {
				former[n.Key] = n
			}
		}
		for j := range nodes {
			n := &nodes[j]
			if n.Item == 0 {
				continue
			}
			prior := former[n.Key]
			delete(former, n.Key)
			held, reasons := blocked(n), pick(n.Reasons, blocks)
			switch {
			case held && prior == nil:
				d.added.add(item(name, n, reasons))
			case held:
				d.recurring.add(item(name, n, reasons))
				// A second problem must not hide behind the first.
				if more := pick(reasons, func(reason string) bool { return h.gained[scope{n.Key, reason}] > 0 }); len(more) > 0 {
					d.added.add(item(name, n, more))
				}
			case prior != nil && judge != nil && judge.Resolved(i, earlier, prior, n, blocks):
				d.resolved.add(item(name, n, nil))
			case prior != nil:
				d.unconfirmed.add(item(name, n, nil))
			}
		}
		for j := range oldNodes {
			if n := &oldNodes[j]; n.Item != 0 && former[n.Key] == n {
				gone := item(name, n, nil)
				gone.Node = 0 // numbered in the previous review only
				d.unconfirmed.add(gone)
			}
		}
		gained, lost, total := wide(h.gained, primary), wide(h.lost, primary), wide(h.total, primary)
		for reason, n := range gained {
			if migration.MissingEvidence(reason) {
				d.limits[Change{Side: name, Kind: "new_evidence_gap"}] += n
			}
		}
		if len(h.unmatched) > 0 {
			d.limits[Change{Side: name, Kind: "unmatched_findings"}] = len(h.unmatched)
		}
		for _, reason := range sideBlockers(total) {
			if n := gained[reason]; n > 0 {
				d.added.add(Item{Side: name, Reasons: []string{reason}, Findings: n})
			}
			if n := total[reason] - gained[reason]; n > 0 {
				d.recurring.add(Item{Side: name, Reasons: []string{reason}, Findings: n})
			}
		}
		solved := make(map[scope]int)
		if blockers := sideBlockers(lost); judge != nil && len(blockers) > 0 {
			newer := later.Newer(earlier)
			shown := make(map[string]*migration.Node)
			for j := range nodes {
				shown[nodes[j].Key] = &nodes[j]
			}
			for at, n := range h.lost {
				if primary[at.key] || !slices.Contains(blockers, at.reason) || now[i].any(at) {
					continue
				}
				if judge.Judge(migration.Former{Side: i, Key: at.key, Reason: at.reason, Newer: newer}, shown[at.key]) == migration.Solved {
					solved[at] = n
				}
			}
		}
		confirmedSide := wide(solved, primary)
		for _, reason := range sideBlockers(lost) {
			if n := confirmedSide[reason]; n > 0 {
				d.resolved.add(Item{Side: name, Reasons: sideReason(reason), Findings: n})
			}
			if n := lost[reason] - confirmedSide[reason]; n > 0 {
				d.unconfirmed.add(Item{Side: name, Reasons: sideReason(reason), Findings: n})
			}
		}
		if h.details > 0 {
			d.changes[Change{Side: name, Kind: "finding_details_changed"}] = h.details
		}
		d.changed = d.changed || h.details > 0 || len(gained)+len(lost) > 0
	}
	d.comparable = !outdated && len(d.limits) == 0 && !progress.Lost.Incomplete()
	d.measurable = d.comparable && !progress.Lost.Added && !incomparable(earlier) && !incomparable(later)
	return d
}

// compare reports the difference, and adds its limits to those of the evidence
// itself.
func (r *Report) compare(in Input, outer map[Change]int) {
	d := in.difference
	if d == nil {
		before := collect(sides(in.Previous))
		var judge *migration.Settled
		if in.Previous.Observation != nil && in.Current.Observation != nil {
			judge = in.Current.Settled(in.Progress.Lost, r.outdated > 0)
		}
		d = compareReviews(in.Previous, &in.Current, &before, in.found, &in.Progress, judge, r.outdated > 0)
	}
	r.comparable, r.measurable = d.comparable, d.measurable
	maps.Copy(outer, d.limits)
	switch {
	case d.changed || d.added.Count > 0:
		r.Change = Changed
	case d.insufficient || !d.comparable:
		r.Change = Unknown
	default:
		r.Change = None
	}
	r.Changes = ordered(d.changes)
	r.New, r.Recurring, r.Resolved, r.Unconfirmed = &d.added, &d.recurring, &d.resolved, &d.unconfirmed
}

// omitted counts claims that a review left out because there were too many.
func omitted(s side) int {
	if o := s.report.Observation; o != nil {
		return o.ClaimsOmitted
	}
	return 0
}

func ordered(counts map[Change]int) []Change {
	list := make([]Change, 0, len(counts))
	for c, n := range counts {
		c.Count = n
		list = append(list, c)
	}
	sorting.Func(list, func(a, b Change) int {
		return cmp.Or(-cmp.Compare(a.Side, b.Side), cmp.Compare(a.Kind, b.Kind))
	})
	return list
}
