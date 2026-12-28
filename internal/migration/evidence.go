// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// proof is the evidence that must be complete before the absence of a finding
// says that it was solved.
type proof uint8

const (
	unknownReason proof = iota
	fromScan            // the row itself and what it refers to
	fromBothScans       // the pair in the other inventory too
	fromStates          // every state that could claim it
	fromEverything
	fromPolicy
)

// proofs has every reason that this program gives for holding something back.
var proofs = map[string]proof{}

func init() {
	for needed, reasons := range map[proof]string{
		fromScan:       "external unknown_ownership unverified_partition cycle missing_dependency inferred_dependency no_observations",
		fromBothScans:  "missing_destination unexpected_destination configuration_drift unresolved_identity ownership_review configuration_not_observed insufficient_discovery",
		fromStates:     "review_ownership duplicate_ownership cross_state_conflict other_side_owner state_only unsupported manual_migration state_not_supplied state_out_of_scope",
		fromEverything: "blocked_dependency",
		fromPolicy:     "policy_active policy_expired policy_ambiguous policy_unmatched policy_unverified",
	} {
		for reason := range strings.FieldsSeq(reasons) {
			proofs[reason] = needed
		}
	}
}

// KnownReason reports whether a reason comes from this program. A file can
// contain any text.
func KnownReason(reason string) bool { return !Blocks(reason) || proofs[reason] != unknownReason }

// MissingEvidence lists the findings that reviews report as exit 3.
func MissingEvidence(reason string) bool {
	switch reason {
	case "missing_dependency", "insufficient_discovery", "state_not_supplied", "no_observations",
		"state_out_of_scope", "configuration_not_observed", "inferred_dependency",
		"policy_unverified", "policy_unmatched":
		return true
	}
	return false
}

// NeedsStates reports whether a missing state could hide a finding.
func NeedsStates(reason string) bool {
	p := proofs[reason]
	return p == fromStates || p == fromEverything
}

// Settled decides from one review alone whether a finding that it does not have
// is solved. Callers rule out old scans and evidence that is no longer listed.
type Settled struct {
	sides    [2]*Report
	complete [2]map[string]bool
	gaps     [2]bool // some scan or state is missing or incomplete
	stateful [2]bool
	paired   [2]map[position]bool
	decided  bool
}

func (r *Report) Settled() *Settled {
	s := &Settled{sides: [2]*Report{r, r.Destination}, decided: len(r.Decisions) > 0}
	for i, side := range s.sides {
		s.complete[i], s.paired[i] = make(map[string]bool), make(map[position]bool)
		for _, c := range side.Coverage {
			s.complete[i][c.Type] = [2]string{c.Source, c.Destination}[i] == inventory.Complete
		}
		s.stateful[i] = !slices.Contains(side.Reasons, "state_not_supplied")
		s.gaps[i] = slices.ContainsFunc(side.Reasons, func(reason string) bool {
			return reason == "insufficient_discovery" || reason == "state_not_supplied" || reason == "no_observations"
		})
	}
	for _, m := range r.Matches {
		s.paired[0][position{m.Type, m.Left}] = true
		s.paired[1][position{m.Type, m.Right}] = true
	}
	return s
}

// Complete reports whether a side read every resource of a type.
func (s *Settled) Complete(side int, kind string) bool { return s.complete[side][kind] }

// Whole judges a finding that concerns a side, not one of its resources.
func (s *Settled) Whole(side int, reason string) bool {
	needed := proofs[reason]
	if needed == fromPolicy {
		return s.decided
	}
	return needed != unknownReason && !s.gaps[side] && (needed == fromScan || !s.gaps[1-side]) && s.identified(side, reason)
}

// Resource judges a finding of a resource that the review still shows.
func (s *Settled) Resource(side int, n *Node, reason string) bool {
	needed := proofs[reason]
	switch {
	case needed == unknownReason || slices.Contains(n.Reasons, reason):
		return false
	case needed == fromPolicy:
		// Without any decision, the file with them may only be missing.
		return s.decided && !slices.ContainsFunc(n.Reasons, func(other string) bool { return strings.HasPrefix(other, "policy_") && other != "policy_active" })
	case n.Item == 0:
		return !s.gaps[side]
	case reason == "missing_destination" || reason == "unexpected_destination":
		return s.paired[side][position{n.Type, n.Item}] // both were seen
	case !s.complete[side][n.Type], n.any("insufficient_discovery", "unverified_partition"):
		return false
	}
	switch needed {
	case fromBothScans:
		return s.complete[1-side][n.Type] && !n.any("unresolved_identity", "configuration_not_observed", "missing_destination", "unexpected_destination")
	case fromStates:
		return s.owned(side, n, reason)
	case fromEverything:
		// Whatever it needs may no longer be visible.
		return !n.any("missing_dependency") && s.stateful[side] && s.identified(side, reason)
	}
	return true
}

func (s *Settled) owned(side int, n *Node, reason string) bool {
	if !s.stateful[side] || reason != "unsupported" && n.any("unsupported") || reason == "review_ownership" && len(n.States) == 0 && !n.any(handedOver) {
		return false
	}
	return s.identified(side, reason)
}

// identified is false if a state holds a claim that could be another owner.
func (s *Settled) identified(side int, reason string) bool {
	if !NeedsStates(reason) || reason == "review_ownership" {
		return true
	}
	if reason == "cross_state_conflict" || reason == "other_side_owner" {
		if !s.stateful[1-side] {
			return false
		}
	}
	for _, r := range s.sides {
		if o := r.Observation; o != nil && (o.Unresolved > 0 || o.ClaimsOmitted > 0 || slices.Contains(o.Lineages, "")) {
			return false
		}
	}
	return true
}
