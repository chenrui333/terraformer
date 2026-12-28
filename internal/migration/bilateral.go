// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"net/url"
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Bilateral reviews state and prerequisites independently on each side.
// A logical pair never establishes shared physical ownership.
func Bilateral(source, destination inventory.Snapshot, left, right relationships.Report, owners, target *adoption.Report, diff comparison.Report, impact string, show bool) (Report, error) {
	owners, diff = handover(source, destination, owners, target, diff)
	r, err := classify(source, left, owners, diff, show)
	if err != nil {
		return Report{}, err
	}
	d, err := classify(destination, right, target, comparison.Report{Migration: diff.Migration}, show)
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
		r.Observation.record(r.claims(source, left, owners, diff, false))
		d.Observation.record(d.claims(destination, right, target, diff, true))
		r.Observation.Unresolved = owners.UnresolvedClaims(source, destination)
		d.Observation.Unresolved = target.UnresolvedClaims(destination, source)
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
			physical[physicalKey(right.Nodes.Key(i), n.Type)] = n
		}
	}
	for i := range r.Nodes {
		n := &r.Nodes[i]
		if n.Item == 0 || len(n.States) == 0 {
			continue
		}
		if other := physical[physicalKey(left.Nodes.Key(i), n.Type)]; other != nil {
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
	if err := r.dependencies(left, impact); err != nil {
		return Report{}, err
	}
	if err := d.dependencies(right, ""); err != nil {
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
	if opposite == nil {
		return
	}
	type claims = func(account, region, id string) ([]int, bool)
	byType := make(map[string][]inventory.Resource, len(snapshot.Collections))
	claimed := make(map[string]claims, len(snapshot.Collections))
	for i := range snapshot.Collections {
		c := &snapshot.Collections[i]
		byType[c.Type] = c.Resources
		claimed[c.Type] = opposite.OutsideClaims(c)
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
		var ambiguous bool
		n.OtherStates, ambiguous = claimed[n.Type](account, snapshot.Region, res.ID)
		if ambiguous {
			// The other state may own this observation, or a similar one.
			n.mark("unsupported")
			r.flag("unsupported", 5)
		}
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

// physicalKey reduces a graph key to the object that adoption would match.
func physicalKey(key, kind string) string {
	if kind == "aws_dynamodb_global_table" {
		// The regional list exposes one legacy table in each replica region.
		// Replace only the region component of provider/account/region/type/id.
		parts := strings.SplitN(key, "/", 5)
		parts[2] = inventory.AWSPartition(parts[2])
		return strings.Join(parts, "/")
	}
	// Identity.Key escapes slashes inside each component.
	start := strings.LastIndexByte(key, '/') + 1
	id, err := url.QueryUnescape(key[start:])
	if err != nil {
		return key
	}
	return key[:start] + url.QueryEscape(adoption.CanonicalID(kind, id))
}
