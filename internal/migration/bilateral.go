// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Bilateral reviews state and prerequisites independently on each side.
// A logical pair never establishes shared physical ownership.
func Bilateral(source, destination inventory.Snapshot, left, right relationships.Report, owners, target *adoption.Report, diff comparison.Report, impact string, show bool) (Report, error) {
	r, sourceIndex, err := classify(source, left, owners, diff, show)
	if err != nil {
		return Report{}, err
	}
	d, targetIndex, err := classify(destination, right, target, comparison.Report{Migration: diff.Migration}, show)
	if err != nil {
		return Report{}, err
	}
	r.checkAliases(source, target)
	d.checkAliases(destination, owners)
	r.Version = 2
	r.Destination = &d
	if show {
		r.Observation = observation(source, owners)
		d.Observation = observation(destination, target)
	}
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
	if err := r.dependencies(left, sourceIndex, impact); err != nil {
		return Report{}, err
	}
	if err := d.dependencies(right, targetIndex, ""); err != nil {
		return Report{}, err
	}
	for _, reason := range d.Reasons {
		r.flag("destination_"+reason, d.ExitCode)
	}
	if r.ExitCode != 0 && d.ExitCode == 0 {
		d.flag("source_review_required", r.ExitCode)
	}
	r.finish()
	d.finish()
	return r, nil
}

func (r *Report) checkAliases(snapshot inventory.Snapshot, opposite *adoption.Report) {
	if opposite == nil || opposite.OutOfScope == 0 {
		return
	}
	byType := make(map[string][]inventory.Resource, len(snapshot.Collections))
	for _, c := range snapshot.Collections {
		byType[c.Type] = c.Resources
	}
	for i := range r.Nodes {
		n := &r.Nodes[i]
		if n.Item == 0 {
			continue
		}
		res := byType[n.Type][n.Item-1]
		account := snapshot.Account
		if res.OwnerAccount != "" {
			account = res.OwnerAccount
		}
		n.OtherStates = opposite.OutsideStates(account, snapshot.Region, n.Type, res.ID)
		if len(n.OtherStates) == 0 {
			continue
		}
		reason := "other_side_owner"
		if len(n.States) > 0 {
			reason = "cross_state_conflict"
		}
		if snapshot.Region == "global" && snapshot.Provenance == nil {
			reason = "unverified_partition"
		}
		n.mark(reason)
		r.flag(reason, 6)
	}
}

func physicalKey(key, kind string) string {
	switch kind {
	case "aws_iam_role":
		return strings.ToLower(key)
	case "aws_iam_role_policy_attachment", "aws_iam_user_policy_attachment", "aws_iam_group_policy_attachment":
		// Identity.Key escapes the slash between principal and policy ARN.
		// Only the principal is case-insensitive, not the policy path or name.
		start := strings.LastIndexByte(key, '/') + 1
		if end := strings.Index(key[start:], "%2F"); end >= 0 {
			return key[:start] + strings.ToLower(key[start:start+end]) + key[start+end:]
		}
	case "aws_dynamodb_global_table":
		// The regional list exposes one legacy table in each replica region.
		// Replace only the region component of provider/account/region/type/id.
		parts := strings.SplitN(key, "/", 5)
		parts[2] = inventory.AWSPartition(parts[2])
		return strings.Join(parts, "/")
	}
	return key
}
