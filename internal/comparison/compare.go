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
	"github.com/chenrui333/terraformer/internal/sorting"
)

type Report struct {
	// Matches contains only observed, explicitly paired migration endpoints.
	Matches []Match `json:"-"`
	// What the two scans of a migration within one account and region do not
	// show alike about the same object.
	objects   []object
	Migration []Review  `json:"migration"`
	Compared  int       `json:"compared"`
	Findings  []Finding `json:"findings"`
}

type Match struct {
	Type  string `json:"type"`
	Left  int    `json:"source_item"`
	Right int    `json:"destination_item"`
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
	detail    string
}

// Detail distinguishes migration findings that otherwise look alike: the
// endpoints of a pair that is not fully observed, or the relationships behind a dependency
// finding. It contains identifiers and must never be printed. It is empty for
// findings that the exported fields already identify.
func (f Finding) Detail() string { return f.detail }

// Endpoints is the detail of a mapped pair that is not fully observed. An owner
// is empty unless it is another account.
func Endpoints(left, leftOwner, right, rightOwner string) string {
	return fmt.Sprintf("%q", []string{left, leftOwner, right, rightOwner})
}

type comparison struct {
	migration bool
	Report
	left, right side
	same        bool
	rules       mapping
	review      *Review
	fields      []string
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
	return CompareSnapshots(l, r, rules)
}

// CompareSnapshots compares validated, normalized snapshots as returned by
// inventory.Read. It does not modify either snapshot. Rules may be nil.
func CompareSnapshots(left, right inventory.Snapshot, rules io.Reader) (Report, error) {
	return compareSnapshots(left, right, rules, false)
}

// CompareMigration requires evidence for a distinct destination. Unlike
// ordinary drift detection, a second sighting of the source is not a move.
func CompareMigration(left, right inventory.Snapshot, rules io.Reader) (Report, error) {
	report, err := compareSnapshots(left, right, rules, true)
	if err == nil && left.Account == right.Account && left.Region == right.Region {
		report.objects, err = compareObjects(left, right)
	}
	return report, err
}

// An object is one resource in both scans.
type object struct {
	Match
	id         string
	findings   []Finding
	unobserved []string // fields that neither scan has
}

// WithObjects adds the evidence for the selected objects, and also what is
// missing from it, as if each were mapped to itself.
func (report Report) WithObjects(selected func(Match) bool) Report {
	report.Findings, report.Migration = slices.Clone(report.Findings), slices.Clone(report.Migration)
	types := make(map[string]*Review, len(report.Migration))
	for i := range report.Migration {
		types[report.Migration[i].Type] = &report.Migration[i]
	}
	for _, o := range report.objects {
		review := types[o.Type]
		if review == nil || !selected(o.Match) {
			continue
		}
		review.Compared++
		review.Configuration.Unobserved += len(o.unobserved)
		for _, field := range o.unobserved {
			review.omit(o.id, o.id, field)
		}
		report.Findings = append(report.Findings, o.findings...)
	}
	return report
}

// compareObjects ignores references that both scans show alike, even if they
// lead to something that neither shows.
func compareObjects(left, right inventory.Snapshot) ([]object, error) {
	report, err := compareSnapshots(left, right, nil, false)
	if err != nil {
		return nil, err
	}
	findings := make(map[Match][]Finding)
	for _, f := range report.Findings {
		m := Match{f.Type, f.Left, f.Right}
		findings[m] = append(findings[m], f)
	}
	var objects []object
	for _, a := range left.Collections {
		spec, _ := inventory.Lookup(a.Type)
		for _, b := range right.Collections {
			if a.Type != b.Type {
				continue
			}
			index := positions(b.Resources)
			for i := range a.Resources {
				x, j := &a.Resources[i], index[a.Resources[i].ID]
				if j == 0 {
					continue
				}
				y := &b.Resources[j-1]
				o := object{Match: Match{a.Type, i + 1, j}, id: x.ID}
				for _, f := range findings[o.Match] {
					reference := f.Field == "dependencies" || f.Field == "trusted_principals"
					if !reference || !slices.Equal(x.Links, y.Links) || !slices.Equal(x.Dependencies, y.Dependencies) {
						o.findings = append(o.findings, f)
					}
				}
				for _, field := range spec.Fields {
					_, before := x.Config[field]
					if _, after := y.Config[field]; !before && !after {
						o.unobserved = append(o.unobserved, field)
					}
				}
				objects = append(objects, o)
			}
		}
	}
	return objects, nil
}

func compareSnapshots(left, right inventory.Snapshot, rules io.Reader, migration bool) (Report, error) {
	if err := inventory.CheckAWSScopes(left, right); err != nil {
		return Report{}, err
	}
	if (left.Region == "global") != (right.Region == "global") {
		return Report{}, errors.New("cannot compare global and regional snapshots")
	}
	types := make(map[string]bool)
	for _, s := range []inventory.Snapshot{left, right} {
		if s.Provider != "aws" {
			return Report{}, errors.New("comparison requires scoped AWS snapshots")
		}
		for _, c := range s.Collections {
			types[c.Type] = true
		}
	}
	m, err := readMapping(rules, left, right)
	if err != nil {
		return Report{}, invalidMapping{err}
	}
	for typ := range m.pairs {
		types[typ] = true
	}
	report := comparison{
		migration: migration,
		Report:    Report{Findings: []Finding{}, Migration: make([]Review, 0, len(types))},
		left:      newSide(left, m.left, m.right),
		right:     newSide(right, m.right, m.left),
		rules:     m,
		same:      !migration && left.Account == right.Account && left.Region == right.Region,
	}
	for typ, pairs := range m.pairs {
		for _, p := range pairs {
			if !report.left.matchesOwner(typ, p.Left, p.LeftOwner) || !report.right.matchesOwner(typ, p.Right, p.RightOwner) {
				return Report{}, invalidMapping{errors.New("mapping owner does not match observed endpoint")}
			}
		}
		if migration && typ != "principal" && left.Region == right.Region {
			// Drop both labels before comparing any type so dependencies on
			// self-paired objects cannot appear independently verified.
			m.pairs[typ] = slices.DeleteFunc(pairs, func(p pair) bool {
				if p.Left != p.Right || cmp.Or(p.LeftOwner, left.Account) != cmp.Or(p.RightOwner, right.Account) {
					return false
				}
				// Neither endpoint exists: keep the pair for the normal
				// unknown-presence finding. There is no observed row that
				// could incorrectly resolve to its label.
				if report.left.positions[typ][p.Left] == 0 && report.right.positions[typ][p.Right] == 0 {
					return false
				}
				delete(m.left, identity{typ, p.Left})
				delete(m.right, identity{typ, p.Right})
				return true
			})
		}
	}
	for _, typ := range slices.Sorted(maps.Keys(types)) {
		spec, _ := inventory.Lookup(typ)
		report.fields = spec.Fields
		start := len(report.Findings)
		a, b := report.left.collection(typ), report.right.collection(typ)
		report.Migration = append(report.Migration, Review{Type: typ, Service: spec.Service, Left: a.Status, Right: b.Status})
		report.review = &report.Migration[len(report.Migration)-1]
		if a.Status != inventory.Complete || b.Status != inventory.Complete {
			report.add(Finding{Type: typ}, "unknown", "coverage", "left="+a.Status+" right="+b.Status)
		} else {
			report.compareType(typ, a.Resources, b.Resources)
		}
		report.review.Readiness = report.review.readiness(report.Findings[start:])
	}
	return report.Report, nil
}

type side struct {
	account, region  string
	collections      map[string]inventory.Collection
	positions        map[string]map[string]int
	labels, opposite map[identity]string
}

func newSide(s inventory.Snapshot, labels, opposite map[identity]string) side {
	index := side{account: s.Account, region: s.Region, labels: labels, opposite: opposite,
		collections: make(map[string]inventory.Collection, len(s.Collections)),
		positions:   make(map[string]map[string]int, len(s.Collections))}
	for _, c := range s.Collections {
		index.collections[c.Type] = c
		if c.Status == inventory.Complete {
			index.positions[c.Type] = positions(c.Resources)
		}
	}
	return index
}

func (s side) collection(typ string) inventory.Collection {
	if c, ok := s.collections[typ]; ok {
		return c
	}
	return inventory.Collection{Status: "not_collected"}
}

func (s side) matchesOwner(typ, id, owner string) bool {
	i := s.positions[typ][id]
	return i == 0 || s.collections[typ].Resources[i-1].OwnerAccount == owner
}

func (s side) external(typ, id string) bool {
	i := s.positions[typ][id]
	return i != 0 && s.collections[typ].Resources[i-1].Ownership != "account"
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
	a, b := report.left.positions[typ], report.right.positions[typ]
	pairs := m.pairs[typ]
	sorting.Func(pairs, func(x, y pair) int { return cmp.Compare(x.LogicalID, y.LogicalID) })
	for _, p := range pairs {
		i, j := a[p.Left], b[p.Right]
		f := Finding{Type: typ, LogicalID: p.LogicalID, Left: i, Right: j}
		if i == 0 && j == 0 {
			if report.migration {
				f.detail = Endpoints(p.Left, p.LeftOwner, p.Right, p.RightOwner)
			}
			report.add(f, "unknown", "presence", "neither mapped endpoint observed")
			continue
		}
		if i == 0 || j == 0 {
			if report.migration {
				f.detail = Endpoints(p.Left, p.LeftOwner, p.Right, p.RightOwner)
			}
			report.addAbsence(f, "mapped endpoint absent")
			continue
		}
		if report.migration {
			report.Matches = append(report.Matches, Match{Type: typ, Left: i, Right: j})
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
		if !report.same || m.right[k] != "" || x.Ownership != "account" || report.right.external(typ, x.ID) {
			report.add(f, "ambiguous", "identity", "explicit mapping required")
			continue
		}
		if f.Right = b[x.ID]; f.Right == 0 {
			report.addAbsence(f, "left only")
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
		if !report.same || m.left[k] != "" || y.Ownership != "account" || report.left.external(typ, y.ID) {
			report.add(f, "ambiguous", "identity", "explicit mapping required")
		} else if a[y.ID] == 0 {
			report.addAbsence(f, "right only")
		}
	}
}

// addAbsence reports a row that one complete scan does not have.
func (report *comparison) addAbsence(f Finding, reason string) {
	if spec, _ := inventory.Lookup(f.Type); spec.Partial {
		report.add(f, "unknown", "presence", "a complete scan cannot prove absence")
		return
	}
	report.add(f, "drift", "presence", reason)
}

//go:noinline
func (report *Report) add(f Finding, kind, field, reason string) {
	f.Kind, f.Field, f.Reason = kind, field, reason
	report.Findings = append(report.Findings, f)
}

func (report *comparison) comparePair(f Finding, a, b inventory.Resource, expected []expectation) {
	report.Compared++
	report.review.Compared++
	if a.Ownership != "account" || b.Ownership != "account" {
		report.review.OwnershipReview++
	}
	parity := &report.review.Configuration
	for _, field := range report.fields {
		x, okX := a.Config[field]
		y, okY := b.Config[field]
		if !okX && !okY && !slices.ContainsFunc(expected, func(e expectation) bool { return e.Field == field }) {
			parity.Unobserved++
			if report.migration {
				report.review.omit(a.ID, b.ID, field)
			}
			continue
		}
		if strings.TrimSpace(x) == "" || strings.TrimSpace(y) == "" {
			parity.Unknown++
			report.add(f, "unknown", field, "missing observation")
			continue
		}
		if x == y {
			parity.Equal++
			continue
		}
		if slices.Contains(expected, expectation{field, x, y}) {
			parity.Expected++
			report.add(f, "expected", field, "matches scoped expectation")
		} else {
			parity.Drift++
			report.add(f, "drift", field, "different values")
		}
	}
	report.compareDependencies(f, a, b)
}

// IAM principals are literals, not inventory resources. One that both roles
// trust stands for itself, even if the mapping gives it another counterpart.
func principals(ids, other []string, labels map[identity]string) (map[identity]bool, bool) {
	result := make(map[identity]bool, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil, false
		}
		k := identity{"principal", id}
		if label := labels[k]; label != "" && !slices.Contains(other, id) {
			k = identity{"logical", label}
		}
		result[k] = true
	}
	return result, true
}
