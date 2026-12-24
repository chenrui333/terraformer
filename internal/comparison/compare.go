// SPDX-License-Identifier: Apache-2.0

// Package comparison compares the public projection of two offline inventories.
package comparison

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// Only literal field names from this table can reach a report.
var fields = map[string][]string{
	"aws_vpc":            {"cidr", "tenancy"},
	"aws_subnet":         {"cidr", "public_ip_on_launch", "zone_id"},
	"aws_security_group": {},
	"aws_iam_role":       {"path", "max_session_seconds"},
	"aws_db_instance":    {"engine", "engine_version", "instance_class", "encrypted", "multi_az", "storage_type", "parameter_group", "option_group"},
	"aws_rds_cluster":    {"engine", "engine_version", "encrypted", "port", "parameter_group"},
}

type Report struct {
	Compared int       `json:"compared"`
	Findings []Finding `json:"findings"`
}

// Left and Right are one-based positions within each ID-sorted collection.
// Never copy identifiers, permission details or config values from snapshots.
type Finding struct {
	Kind      string `json:"kind"`
	Type      string `json:"type"`
	LogicalID string `json:"logical_id,omitempty"`
	Left      int    `json:"left,omitempty"`
	Right     int    `json:"right,omitempty"`
	Field     string `json:"field"`
	Reason    string `json:"reason"`
}

type comparison struct {
	Report
	left, right inventory.Snapshot
	same        bool
	rules       mapping
}

// Compare reads two snapshots and an optional, directional mapping document.
func Compare(left, right, rules io.Reader) (Report, error) {
	l, err := inventory.Read(left)
	if err != nil {
		return Report{}, fmt.Errorf("left: %w", err)
	}
	r, err := inventory.Read(right)
	if err != nil {
		return Report{}, fmt.Errorf("right: %w", err)
	}
	if (l.Region == "global") != (r.Region == "global") {
		return Report{}, errors.New("cannot compare global and regional snapshots")
	}
	types := make(map[string]bool)
	for _, s := range []inventory.Snapshot{l, r} {
		if s.Provider != "aws" || len(s.Account) != 12 || strings.Trim(s.Account, "0123456789") != "" || strings.TrimSpace(s.Region) == "" {
			return Report{}, errors.New("comparison requires scoped AWS snapshots")
		}
		for _, c := range s.Collections {
			if fields[c.Type] == nil || (c.Type == "aws_iam_role") != (s.Region == "global") {
				return Report{}, errors.New("unsupported or out-of-scope inventory type for comparison")
			}
			types[c.Type] = true
		}
	}
	m, err := readMapping(rules, l, r)
	if err != nil {
		return Report{}, invalidMapping{err}
	}
	for typ := range m.pairs {
		types[typ] = true
	}
	report := comparison{
		Report: Report{Findings: []Finding{}},
		left:   l, right: r, rules: m,
		same: l.Account == r.Account && l.Region == r.Region,
	}
	for _, typ := range slices.Sorted(maps.Keys(types)) {
		a, b := collection(l, typ), collection(r, typ)
		if a.Status != inventory.Complete || b.Status != inventory.Complete {
			report.Findings = append(report.Findings, Finding{Kind: "unknown", Type: typ, Field: "coverage", Reason: "left=" + a.Status + " right=" + b.Status})
			continue
		}
		report.compareType(typ, a.Resources, b.Resources)
	}
	return report.Report, nil
}

func collection(s inventory.Snapshot, typ string) inventory.Collection {
	for _, c := range s.Collections {
		if c.Type == typ {
			return c
		}
	}
	return inventory.Collection{Status: "not_collected"}
}

func positions(resources []inventory.Resource) map[string]int {
	pos := make(map[string]int, len(resources))
	for i, r := range resources {
		pos[r.ID] = i + 1
	}
	return pos
}

func (report *comparison) compareType(typ string, left, right []inventory.Resource) {
	m := report.rules
	a, b := positions(left), positions(right)
	pairs := m.pairs[typ]
	slices.SortFunc(pairs, func(x, y pair) int { return cmp.Compare(x.LogicalID, y.LogicalID) })
	for _, p := range pairs {
		i, j := a[p.Left], b[p.Right]
		f := Finding{Type: typ, LogicalID: p.LogicalID, Left: i, Right: j}
		if i == 0 && j == 0 {
			report.add(f, "unknown", "presence", "neither mapped endpoint observed")
			continue
		}
		if i == 0 || j == 0 {
			report.add(f, "drift", "presence", "mapped endpoint absent")
			continue
		}
		report.comparePair(f, left[i-1], right[j-1], p.Expected)
	}
	// Explicit pairs reserve both endpoints, including ones not observed.
	for i, x := range left {
		k := identity{typ, x.ID}
		if m.left[k] != "" {
			continue
		}
		f := Finding{Type: typ, Left: i + 1}
		if !report.same || m.right[k] != "" {
			report.add(f, "ambiguous", "identity", "explicit mapping required")
			continue
		}
		if f.Right = b[x.ID]; f.Right == 0 {
			report.add(f, "drift", "presence", "left only")
			continue
		}
		report.comparePair(f, x, right[f.Right-1], nil)
	}
	for j, y := range right {
		k := identity{typ, y.ID}
		if m.right[k] != "" {
			continue
		}
		f := Finding{Type: typ, Right: j + 1}
		if !report.same || m.left[k] != "" {
			report.add(f, "ambiguous", "identity", "explicit mapping required")
		} else if a[y.ID] == 0 {
			report.add(f, "drift", "presence", "right only")
		}
	}
}

func (report *Report) add(f Finding, kind, field, reason string) {
	f.Kind, f.Field, f.Reason = kind, field, reason
	report.Findings = append(report.Findings, f)
}

func (report *comparison) comparePair(f Finding, a, b inventory.Resource, expected []expectation) {
	report.Compared++
	for _, field := range fields[f.Type] {
		x, okX := a.Config[field]
		y, okY := b.Config[field]
		if !okX && !okY {
			continue
		}
		if strings.TrimSpace(x) == "" || strings.TrimSpace(y) == "" {
			report.add(f, "unknown", field, "missing observation")
			continue
		}
		if x == y {
			continue
		}
		if slices.Contains(expected, expectation{field, x, y}) {
			report.add(f, "expected", field, "matches scoped expectation")
		} else {
			report.add(f, "drift", field, "different values")
		}
	}
	report.compareDependencies(f, a.Dependencies, b.Dependencies)
}

func (report *comparison) compareDependencies(f Finding, a, b []string) {
	field := "dependencies"
	var target string
	switch f.Type {
	case "aws_subnet", "aws_security_group":
		if len(a) == 0 || len(b) == 0 {
			report.add(f, "unknown", field, "missing VPC reference")
			return
		}
		target = "aws_vpc"
	case "aws_db_instance":
		target = "aws_rds_cluster"
	case "aws_iam_role":
		field, target = "trusted_principals", "principal"
	}
	if len(a)+len(b) == 0 {
		return
	}
	m := report.rules
	if target == "principal" {
		x, okX := principals(a, m.left)
		y, okY := principals(b, m.right)
		if !okX || !okY {
			report.add(f, "ambiguous", field, "invalid principal")
		} else if !maps.Equal(x, y) {
			report.add(f, "drift", field, "different relationships")
		}
		return
	}
	if target == "" || len(a) > 1 || len(b) > 1 {
		report.add(f, "ambiguous", field, "unsupported relationship")
		return
	}
	left, right := collection(report.left, target), collection(report.right, target)
	if left.Status != inventory.Complete || right.Status != inventory.Complete {
		report.add(f, "unknown", field, "incomplete target coverage")
		return
	}
	x, okX := resolve(left, a, report.same, m.left, m.right)
	y, okY := resolve(right, b, report.same, m.right, m.left)
	if !okX || !okY {
		report.add(f, "ambiguous", field, "unresolved dependency")
	} else if x != y {
		report.add(f, "drift", field, "different relationships")
	}
}

// A label identifies a counterpart, not evidence that the target exists.
// Use the same endpoint reservations as the resource comparison itself.
func resolve(c inventory.Collection, ids []string, same bool, labels, opposite map[identity]string) (identity, bool) {
	if len(ids) == 0 {
		return identity{}, true // standalone DB instance
	}
	id := ids[0]
	_, found := slices.BinarySearchFunc(c.Resources, id, func(r inventory.Resource, key string) int {
		return cmp.Compare(r.ID, key)
	})
	if !found || strings.TrimSpace(id) == "" {
		return identity{}, false
	}
	k := identity{c.Type, id}
	if label := labels[k]; label != "" {
		return identity{"logical", label}, true
	}
	return k, same && opposite[k] == ""
}

// IAM principals are literals, not inventory resources.
func principals(ids []string, labels map[identity]string) (map[identity]bool, bool) {
	result := make(map[identity]bool, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil, false
		}
		k := identity{"principal", id}
		if label := labels[k]; label != "" {
			k = identity{"logical", label}
		}
		result[k] = true
	}
	return result, true
}
