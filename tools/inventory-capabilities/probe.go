// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
)

type capability struct {
	Linked, Empty, Comparable, Match, Import, Move bool
	DriftFields                                    int
}

// Round-trip each distinct observation through the public snapshot decoder once.
func observation(snapshot inventory.Snapshot) (inventory.Snapshot, error) {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return inventory.Snapshot{}, err
	}
	return inventory.Read(bytes.NewReader(data))
}

func (row *capability) probeComparison(kind string, spec inventory.Capability) error {
	region := "us-east-1"
	if spec.Global {
		region = "global"
	}
	snapshot := inventory.Snapshot{
		Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: region,
		Collections: []inventory.Collection{{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{}}},
	}
	empty, err := observation(snapshot)
	if err != nil {
		return err
	}
	report, err := comparison.CompareSnapshots(empty, empty, nil)
	if err != nil {
		return err
	}
	if len(report.Migration) != 1 || report.Migration[0].Type != kind || report.Compared != 0 || len(report.Findings) != 0 {
		return fmt.Errorf("unexpected empty collection review")
	}
	row.Empty = true

	resource := inventory.Resource{ID: "probe", Ownership: "account", Config: make(map[string]string, len(spec.Fields))}
	for _, field := range spec.Fields {
		resource.Config[field] = "before"
	}
	// These types require a resolved VPC even for an otherwise identical pair.
	if kind == "aws_subnet" || kind == "aws_security_group" {
		resource.Links = []inventory.Link{{Relation: "vpc", Type: "aws_vpc", ID: "parent"}}
		snapshot.Collections = append(snapshot.Collections, inventory.Collection{
			Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "parent", Ownership: "account"}},
		})
		empty, err = observation(snapshot)
		if err != nil {
			return err
		}
	}
	snapshot.Collections[0].Resources = []inventory.Resource{resource}
	baseline, err := observation(snapshot)
	if err != nil {
		return err
	}
	check := func(left, right inventory.Snapshot, paired int, parity comparison.Parity, readiness, signal, field string) error {
		report, err := comparison.CompareSnapshots(left, right, nil)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(report.Migration, func(r comparison.Review) bool { return r.Type == kind })
		if i < 0 {
			return fmt.Errorf("missing review")
		}
		review := report.Migration[i]
		if review.Compared != paired || review.Configuration != parity || review.Readiness != readiness {
			return fmt.Errorf("want %d pairs, %+v, %s; got %+v", paired, parity, readiness, review)
		}
		if signal == "" {
			if len(report.Findings) != 0 {
				return fmt.Errorf("unexpected findings: %+v", report.Findings)
			}
			return nil
		}
		if len(report.Findings) != 1 {
			return fmt.Errorf("expected one %s finding for %q, got %d", signal, field, len(report.Findings))
		}
		f := report.Findings[0]
		if f.Kind != signal || f.Type != kind || f.Field != field || f.Left != 1 || f.Right != paired {
			return fmt.Errorf("incorrect %s finding for %q: %+v", signal, field, f)
		}
		return nil
	}
	if err := check(baseline, baseline, 1, comparison.Parity{Equal: len(spec.Fields)}, "observations_aligned", "", ""); err != nil {
		return err
	}
	readiness, signal := "review_changes", "drift"
	if spec.Counted {
		readiness, signal = "incomplete", "unknown"
	}
	if err := check(baseline, empty, 0, comparison.Parity{}, readiness, signal, "presence"); err != nil {
		return err
	}
	row.Comparable = true
	for _, field := range spec.Fields {
		resource.Config[field] = "after"
		changed, err := observation(snapshot)
		if err != nil {
			return err
		}
		resource.Config[field] = ""
		blank, err := observation(snapshot)
		if err != nil {
			return err
		}
		resource.Config[field] = inventory.NotSet
		none, err := observation(snapshot)
		if err != nil {
			return err
		}
		delete(resource.Config, field)
		absent, err := observation(snapshot)
		if err != nil {
			return err
		}
		resource.Config[field] = "before"

		// An explicit blank is unknown even when both sides supply it. Only
		// omission on both sides counts as unobserved without a finding.
		equal := len(spec.Fields) - 1
		unknown := comparison.Parity{Equal: equal, Unknown: 1}
		drift := comparison.Parity{Equal: equal, Drift: 1}
		for _, tc := range []struct {
			name        string
			left, right inventory.Snapshot
			parity      comparison.Parity
			readiness   string
			signal      string
		}{
			{"changed", baseline, changed, drift, "review_changes", "drift"},
			{"both not set", none, none, comparison.Parity{Equal: len(spec.Fields)}, "observations_aligned", ""},
			{"left not set", none, baseline, drift, "review_changes", "drift"},
			{"right not set", baseline, none, drift, "review_changes", "drift"},
			{"not set and absent", none, absent, unknown, "incomplete", "unknown"},
			{"blank and not set", blank, none, unknown, "incomplete", "unknown"},
			{"left absent", absent, baseline, unknown, "incomplete", "unknown"},
			{"right absent", baseline, absent, unknown, "incomplete", "unknown"},
			{"both absent", absent, absent, comparison.Parity{Equal: equal, Unobserved: 1}, "partial_projection", ""},
			{"left blank", blank, baseline, unknown, "incomplete", "unknown"},
			{"right blank", baseline, blank, unknown, "incomplete", "unknown"},
			{"both blank", blank, blank, unknown, "incomplete", "unknown"},
			{"blank and absent", blank, absent, unknown, "incomplete", "unknown"},
			{"absent and blank", absent, blank, unknown, "incomplete", "unknown"},
		} {
			if err := check(tc.left, tc.right, 1, tc.parity, tc.readiness, tc.signal, field); err != nil {
				return fmt.Errorf("%s (%s): %w", field, tc.name, err)
			}
		}
		row.DriftFields++
	}
	return nil
}
