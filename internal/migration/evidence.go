// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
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

// complete reports whether a side read every resource of a type.
func (r *Report) complete(side int, kind string) bool {
	return slices.ContainsFunc(r.Coverage, func(c Coverage) bool {
		return c.Type == kind && [2]string{c.Source, c.Destination}[side] == inventory.Complete
	})
}

// absent reports whether a scan proves that a resource which it does not show
// is gone. Some services never promise a complete list. A resource of another
// account can also just not be shared any more.
func (r *Report) absent(side int, key, kind string, newer bool) bool {
	return newer && r.complete(side, kind) && adoption.ProvesAbsence(kind) &&
		r.Observation != nil && strings.HasPrefix(key, "aws/"+r.Observation.Account+"/")
}

// observed is false for a node that only stands for a reference.
func (n *Node) observed() bool { return n.Item != 0 || n.Stage > 0 }

// Verdict says what a later review shows about a finding that it does not have.
type Verdict uint8

const (
	Unsettled Verdict = iota
	Solved
	Gone // with its resource
)

// Former is a finding of an earlier review. Every comparison of reviews, of two
// or of many, must ask the same judge about it.
type Former struct {
	Side      int
	Key, Type string // of its resource, or empty for a side as a whole
	Primary   bool   // the resource was under review, not only in a context
	Reason    string
	// Nothing in a later review could be recognized as the same finding.
	Vague bool
	Newer [2]bool // whether each main scan is newer than that review
}

// Settled is the judge. It reads one review and what that one lacks.
type Settled struct {
	Lost     Lost
	outdated bool
	sides    [2]*Report
	complete [2]map[string]bool
	gaps     [2]bool // some scan or state is missing or incomplete
	stateful [2]bool
	paired   [2]map[position]bool
	context  [2]map[string]bool // keys of resources that only a context shows
	nameless map[string]bool    // what a state without a lineage owns, also on the opposite side
	objects  *succession        // of this review alone, to name them
	decided  bool
}

// Settled judges for this review. Outdated means that a scan has the wrong age.
func (r *Report) Settled(lost Lost, outdated bool) *Settled {
	s := &Settled{Lost: lost, outdated: outdated, sides: [2]*Report{r, r.Destination}, decided: len(r.Decisions) > 0}
	for i, side := range s.sides {
		s.complete[i], s.paired[i], s.context[i] = make(map[string]bool), make(map[position]bool), make(map[string]bool)
		for j := range side.Nodes {
			if n := &side.Nodes[j]; n.Item == 0 && n.observed() {
				s.context[i][n.Key] = true
			}
		}
		for _, c := range side.Coverage {
			s.complete[i][c.Type] = [2]string{c.Source, c.Destination}[i] == inventory.Complete
		}
		s.stateful[i] = !slices.Contains(side.Reasons, "state_not_supplied")
		s.gaps[i] = slices.ContainsFunc(side.Reasons, func(reason string) bool {
			return reason == "insufficient_discovery" || reason == "state_not_supplied" || reason == "no_observations"
		})
	}
	s.objects = &succession{same: sameScope(r, r.Destination)}
	s.nameless = make(map[string]bool)
	eachOwner(s.sides, func(side int, n *Node, _ int, lineage string) {
		if lineage == "" {
			s.nameless[s.objects.key(side, n.Key)] = true
		}
	})
	for _, m := range r.Matches {
		s.paired[0][position{m.Type, m.Left}] = true
		s.paired[1][position{m.Type, m.Right}] = true
	}
	return s
}

// Absent reports whether a resource that is not under review any more is gone.
func (s *Settled) Absent(side int, key, kind string, newer bool) bool {
	return !s.outdated && !s.context[side][key] && s.sides[side].absent(side, key, kind, newer)
}

// Resolved reports whether every finding that counts and that a resource had in
// an earlier report of the same side is solved.
func (s *Settled) Resolved(side int, earlier *Report, former, now *Node, counts func(reason string) bool) bool {
	f := Former{Side: side, Key: former.Key, Type: former.Type, Primary: true, Newer: s.sides[0].Newer(earlier)}
	return !slices.ContainsFunc(former.Reasons, func(reason string) bool {
		f.Reason = reason
		return counts(reason) && s.Judge(f, now) != Solved
	})
}

// Judge gets the node that has the same key now, or nil.
func (s *Settled) Judge(f Former, now *Node) Verdict {
	switch {
	case f.Primary && (now == nil || now.Item == 0):
		// A reference to it says nothing about the resource itself.
		if s.Absent(f.Side, f.Key, f.Type, f.Newer[f.Side]) {
			return Gone
		}
	case f.Vague || s.outdated || s.Lost.Open || s.Lost.Any() || !f.Newer[0] || !f.Newer[1]:
	case f.Key == "" && s.whole(f.Side, f.Reason), now != nil && s.resource(f.Side, now, f.Reason):
		return Solved
	}
	return Unsettled
}

// whole judges a finding that concerns a side, not one of its resources.
func (s *Settled) whole(side int, reason string) bool {
	needed := proofs[reason]
	if needed == fromPolicy {
		return s.decided
	}
	return needed != unknownReason && (needed == fromScan || needed == fromBothScans || s.Lost.Doubts == [2]int{}) && !s.gaps[side] && (needed == fromScan || !s.gaps[1-side]) && s.identified(side, reason)
}

// resource judges a finding of a resource that the review still shows.
func (s *Settled) resource(side int, n *Node, reason string) bool {
	needed := proofs[reason]
	switch {
	case needed == unknownReason || slices.Contains(n.Reasons, reason):
		return false
	case needed == fromPolicy && (!s.decided || slices.ContainsFunc(n.Reasons, func(other string) bool { return strings.HasPrefix(other, "policy_") && other != "policy_active" })):
		return false // without any decision, the file with them may only be missing
	case n.Item == 0:
		return !s.gaps[side] && !n.any("missing_dependency", "insufficient_discovery")
	case s.nameless[s.objects.key(side, n.Key)]:
		return false
	case reason == "missing_destination" || reason == "unexpected_destination":
		return s.paired[side][position{n.Type, n.Item}] // both were seen
	case !s.complete[side][n.Type], n.any("insufficient_discovery", "unverified_partition"):
		return false
	}
	switch needed {
	case fromPolicy:
		return s.complete[1-side][n.Type]
	case fromBothScans:
		return s.complete[1-side][n.Type] && !n.any("unresolved_identity", "configuration_not_observed", "missing_destination", "unexpected_destination")
	case fromStates:
		return s.owned(side, n, reason)
	case fromEverything:
		// Whatever it needs may no longer be visible.
		return s.Lost.Doubts == [2]int{} && !n.any("missing_dependency") && s.stateful[side] && s.identified(side, reason)
	}
	return true
}

func (s *Settled) owned(side int, n *Node, reason string) bool {
	if s.Lost.Owners[side][n.Number] || !s.stateful[side] || reason != "unsupported" && n.any("unsupported") || reason == "review_ownership" && len(n.States) == 0 && !n.any(handedOver) {
		return false
	}
	return s.identified(side, reason)
}

// identified is false if a state holds a claim that could be another owner.
func (s *Settled) identified(side int, reason string) bool {
	if p := proofs[reason]; p != fromStates && p != fromEverything || reason == "review_ownership" {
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
