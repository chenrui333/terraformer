// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Bilateral reviews state and prerequisites independently on each side.
// A logical pair never establishes shared physical ownership.
func Bilateral(source, destination inventory.Snapshot, left, right relationships.Report, owners, target *adoption.Report, diff comparison.Report, impact string, show bool) (Report, error) {
	r, err := Review(source, left, owners, diff, impact, show)
	if err != nil {
		return Report{}, err
	}
	d, err := Review(destination, right, target, comparison.Report{}, "", show)
	if err != nil {
		return Report{}, err
	}
	r.Version = 2
	r.Destination = &d
	r.Matches = diff.Matches
	type item struct {
		kind     string
		position int
	}
	dest := make(map[item]*Node, len(d.Nodes))
	physical := make(map[string]*Node)
	for i := range d.Nodes {
		n := &d.Nodes[i]
		if n.Item == 0 {
			continue
		}
		dest[item{n.Type, n.Item}] = n
		if len(n.States) > 0 {
			physical[physicalKey(right.Nodes[i].Key, n.Type)] = n
		}
	}
	for i := range r.Nodes {
		n := &r.Nodes[i]
		if n.Item == 0 || len(n.States) == 0 {
			continue
		}
		if other := physical[physicalKey(left.Nodes[i].Key, n.Type)]; other != nil {
			reason := "cross_state_conflict"
			if source.Region == "global" && (source.Provenance == nil || destination.Provenance == nil) {
				reason = "unverified_partition"
			}
			n.mark(reason)
			other.mark(reason)
			r.flag(reason, 6)
			d.flag(reason, 6)
		}
	}
	for _, f := range diff.Findings {
		if f.Right == 0 {
			continue
		}
		n := dest[item{f.Type, f.Right}]
		switch f.Kind {
		case "ambiguous":
			n.mark("unresolved_identity")
			d.flag("unresolved_identity", 6)
		case "unknown":
			n.mark("insufficient_discovery")
			d.flag("insufficient_discovery", 3)
		case "expected":
			n.mark("expected_difference")
		case "drift":
			reason := "configuration_drift"
			if f.Left == 0 {
				reason = "unexpected_destination"
			}
			n.mark(reason)
			d.flag(reason, 2)
		}
	}
	for _, reason := range d.Reasons {
		r.flag("destination_"+reason, d.ExitCode)
	}
	if r.ExitCode != 0 && d.ExitCode == 0 {
		d.flag("source_review_required", r.ExitCode)
	}
	for _, side := range []*Report{&r, &d} {
		if r.ExitCode != 0 {
			for i := range side.Nodes {
				n := &side.Nodes[i]
				n.Reasons = slices.DeleteFunc(n.Reasons, func(reason string) bool { return reason == "ready_for_review" })
				slices.Sort(n.Reasons)
			}
		}
		slices.Sort(side.Reasons)
	}
	return r, nil
}

func physicalKey(key, kind string) string {
	if kind == "aws_iam_role" {
		return strings.ToLower(key)
	}
	return key
}
