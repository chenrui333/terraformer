// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"errors"
	"slices"
	"strings"
)

const (
	Pass         = "pass"
	Fail         = "fail"
	NotEvaluable = "not_evaluable"
)

// Gate counts the findings it looked for. A gate that found none without the
// evidence to rule them out is not evaluable, and does not pass.
type Gate struct {
	Name   string `json:"name"`
	Result string `json:"result"`
	Count  int    `json:"count"`
}

var gateNames = []string{
	"new-blockers", "blockers", "ownership-conflicts", "incomplete-evidence",
	"stale-evidence", "drift", "unreviewed-changes",
}

// GateList names the supported gates for help and diagnostics.
func GateList() string { return strings.Join(gateNames, ", ") }

// CheckGates rejects unknown or repeated names and returns report order.
func CheckGates(names []string) ([]string, error) {
	for i, name := range names {
		if !slices.Contains(gateNames, name) || slices.Contains(names[:i], name) {
			return nil, errors.New("--fail-on requires distinct gates from: " + GateList())
		}
	}
	ordered := make([]string, 0, len(names))
	for _, name := range gateNames {
		if slices.Contains(names, name) {
			ordered = append(ordered, name)
		}
	}
	return ordered, nil
}

// NeedsPrevious reports whether a gate compares with an earlier review.
func NeedsPrevious(gate string) bool { return gate == "new-blockers" || gate == "unreviewed-changes" }

// Failed reports whether any requested gate did not pass.
func (r *Report) Failed() bool {
	return slices.ContainsFunc(r.Gates, func(g Gate) bool { return g.Result != Pass })
}

func (r *Report) evaluate(in Input, current [2]side) {
	for _, name := range in.Gates {
		count, conclusive := r.measure(name, in, current)
		result := Pass
		switch {
		case count > 0:
			result = Fail
		case !conclusive || r.outdated > 0 || in.Progress.Lost.Any():
			result = NotEvaluable
		}
		r.Gates = append(r.Gates, Gate{name, result, count})
	}
}

// measure returns matching findings, and whether finding none is conclusive.
func (r *Report) measure(name string, in Input, current [2]side) (int, bool) {
	reported := func(reason string) bool {
		return slices.ContainsFunc(current[:], func(s side) bool { return slices.Contains(s.report.Reasons, reason) })
	}
	carried := func(reasons ...string) bool {
		return slices.ContainsFunc(r.Counts, func(c Count) bool {
			return c.Service != "unattributed" && slices.Contains(reasons, c.Reason)
		})
	}
	limited := func(kind string) bool {
		return slices.ContainsFunc(r.Limits, func(c Change) bool { return c.Kind == kind })
	}
	observed := len(r.Evidence.Coverage) == 0 && !reported("no_observations")
	switch name {
	case "blockers":
		return r.Blockers.Count, r.Readiness != Incomplete
	case "ownership-conflicts":
		// State for other scopes and types is common and cannot claim an
		// object under review. Missing state or an unmatched ID could.
		return r.Conflicts.Count, observed && !reported("state_not_supplied") && !limited("state_only_without_coverage") && !limited("unresolved_state_claims") && !limited(doubtful) &&
			!carried("unsupported", "unverified_partition")
	case "incomplete-evidence":
		return len(r.Evidence.Incomplete) + r.outdated, true
	case "stale-evidence":
		return r.aged("stale", "contradictory"), r.aged("unverified") == 0 && len(r.Evidence.Freshness) > 0
	case "drift":
		count, conclusive := 0, observed && !carried("insufficient_discovery", "configuration_not_observed")
		for _, c := range in.Current.Changes {
			switch c.Kind {
			case "drift":
				count++
			case "expected":
			default:
				conclusive = false
			}
		}
		return count, conclusive
	case "new-blockers", "unreviewed-changes":
		if in.Previous == nil {
			return 0, false
		}
		changed, conclusive := 0, r.comparable
		for _, c := range r.Changes {
			if c.Kind == "finding_details_changed" {
				changed += c.Count
			}
		}
		for _, e := range in.Progress.Events {
			if e.Changed() {
				changed++
			}
			// Gaps that recur in both reviews still allow comparing blockers,
			// but not concluding that nothing else changed. Others are limits.
			if e.Insufficient() && name == "unreviewed-changes" {
				conclusive = false
			}
		}
		if name == "unreviewed-changes" {
			if r.Change == Changed {
				changed = max(changed, 1)
			}
			return changed, conclusive
		}
		return r.New.Count, conclusive && !reported("state_not_supplied") && !reported("no_observations")
	}
	return 0, false
}
