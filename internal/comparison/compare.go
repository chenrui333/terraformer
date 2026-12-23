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
	m, err := readMapping(rules, l, r)
	if err != nil {
		return Report{}, err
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
	for typ := range m.pairs {
		types[typ] = true
	}
	report := Report{Findings: []Finding{}}
	for _, typ := range slices.Sorted(maps.Keys(types)) {
		a, b := collection(l, typ), collection(r, typ)
		if a.Status != inventory.Complete || b.Status != inventory.Complete {
			report.Findings = append(report.Findings, Finding{Kind: "unknown", Type: typ, Field: "coverage", Reason: "left=" + a.Status + " right=" + b.Status})
			continue
		}
		same := l.Account == r.Account && l.Region == r.Region
		report.compareType(typ, a.Resources, b.Resources, same, m)
	}
	return report, nil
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

func (report *Report) compareType(typ string, left, right []inventory.Resource, same bool, m mapping) {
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
		report.comparePair(f, left[i-1], right[j-1], same, m, p.Expected)
	}
	// Explicit pairs reserve both endpoints, including ones not observed.
	for i, x := range left {
		k := identity{typ, x.ID}
		if m.left[k] != "" {
			continue
		}
		f := Finding{Type: typ, Left: i + 1}
		if !same || m.right[k] != "" {
			report.add(f, "ambiguous", "identity", "explicit mapping required")
			continue
		}
		if f.Right = b[x.ID]; f.Right == 0 {
			report.add(f, "drift", "presence", "left only")
			continue
		}
		report.comparePair(f, x, right[f.Right-1], same, m, nil)
	}
	for j, y := range right {
		k := identity{typ, y.ID}
		if m.right[k] != "" {
			continue
		}
		f := Finding{Type: typ, Right: j + 1}
		if !same || m.left[k] != "" {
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

func (report *Report) comparePair(f Finding, a, b inventory.Resource, same bool, m mapping, expected []expectation) {
	report.Compared++
	for _, field := range fields[f.Type] {
		x, okX := a.Config[field]
		y, okY := b.Config[field]
		if okX != okY {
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
	if len(a.Dependencies)+len(b.Dependencies) == 0 {
		return
	}
	x, okX := dependencies(f.Type, a.Dependencies, same, m.left)
	y, okY := dependencies(f.Type, b.Dependencies, same, m.right)
	field := "dependencies"
	if f.Type == "aws_iam_role" {
		field = "trusted_principals"
	}
	if !okX || !okY {
		report.add(f, "ambiguous", field, "unmapped dependency")
	} else if !maps.Equal(x, y) {
		report.add(f, "drift", field, "different relationships")
	}
}

// References outside a shared scope need a mapped target. IAM principal
// literals are compared exactly unless explicitly paired.
func dependencies(typ string, ids []string, same bool, labels map[identity]string) (map[identity]bool, bool) {
	var target string
	switch typ {
	case "aws_iam_role":
		target = "principal"
	case "aws_db_instance":
		target = "aws_rds_cluster"
	case "aws_subnet", "aws_security_group":
		target = "aws_vpc"
	default:
		return nil, false
	}
	result := make(map[identity]bool, len(ids))
	for _, id := range ids {
		k := identity{target, id}
		if strings.TrimSpace(id) == "" {
			return nil, false
		}
		if label := labels[k]; label != "" {
			k = identity{"logical", label}
		} else if !same && target != "principal" {
			return nil, false
		}
		result[k] = true
	}
	return result, true
}
