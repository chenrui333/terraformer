// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"cmp"
	"slices"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// The source has given up an object that exactly one destination state owns.
const handedOver = "handed_over"

// handover finds objects of one account and region that changed only their
// workspace. Both scans show the same object, so it needs neither a pair nor a
// source owner. Any doubt about the owner leaves the findings as they are. That
// the two scans disagree about the object is a finding of its own.
func handover(source, destination inventory.Snapshot, owners, target *adoption.Report, diff comparison.Report) (*adoption.Report, comparison.Report) {
	if owners == nil || target == nil || source.Account != destination.Account || source.Region != destination.Region ||
		source.Region == "global" && (source.Provenance == nil || destination.Provenance == nil) {
		return owners, diff
	}
	local := func(s *inventory.Snapshot, f *adoption.Finding) (string, bool) {
		if f.Item == 0 || f.Coverage != inventory.Complete || f.Unresolved {
			return "", false
		}
		for i := range s.Collections {
			if c := &s.Collections[i]; c.Type == f.Type {
				r := &c.Resources[f.Item-1]
				return f.Type + "/" + r.ID, r.Ownership == "account" && r.OwnerAccount == ""
			}
		}
		return "", false
	}
	taken := make(map[string]int)
	for i := range target.Findings {
		f := &target.Findings[i]
		if f.Status != "managed" || len(f.Owners) != 1 || f.Owners[0].Tainted || f.Owners[0].Deposed {
			continue
		}
		if o, ok := local(&destination, f); ok {
			taken[o] = f.Item
		}
	}
	// Only rows that lack a pair. A mapped one has its own replacement.
	// Those of the destination have negative items.
	row := func(f comparison.Finding) position { return position{f.Type, cmp.Or(f.Left, -f.Right)} }
	unpaired, done := make(map[position]bool), make(map[position]bool)
	for _, f := range diff.Findings {
		if f.Kind == "ambiguous" && f.Field == "identity" {
			unpaired[row(f)] = true
		}
	}
	var findings []adoption.Finding
	for i := range owners.Findings {
		f := &owners.Findings[i]
		if f.Status != "unmanaged" || len(f.Owners) > 0 {
			continue
		}
		o, ok := local(&source, f)
		left, right := position{f.Type, f.Item}, position{f.Type, -taken[o]}
		if !ok || !unpaired[left] || !unpaired[right] {
			continue
		}
		if findings == nil {
			findings = slices.Clone(owners.Findings)
		}
		findings[i].Status = handedOver
		done[left], done[right] = true, true
	}
	if len(done) == 0 {
		return owners, diff
	}
	handed := *owners
	handed.Findings = findings
	diff.Findings = slices.DeleteFunc(slices.Clone(diff.Findings), func(f comparison.Finding) bool {
		return f.Kind == "ambiguous" && f.Field == "identity" && done[row(f)]
	})
	for _, f := range diff.Objects {
		if done[position{f.Type, f.Left}] && done[position{f.Type, -f.Right}] {
			diff.Findings = append(diff.Findings, f)
		}
	}
	return &handed, diff
}
