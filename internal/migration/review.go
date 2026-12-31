// SPDX-License-Identifier: Apache-2.0

// Package migration joins offline evidence. Stages order reviews, not changes.
package migration

import (
	"cmp"
	"errors"
	"slices"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Numbers are one-based positions in the sorted graph. No raw configuration,
// provider addresses, workspace labels or relationship text enter a report.
type Node struct {
	Number      int      `json:"number"`
	Key         string   `json:"key,omitempty"`
	Ownership   string   `json:"ownership"`
	Dependents  int      `json:"dependents"`
	Item        int      `json:"source_item,omitempty"`
	Type        string   `json:"type,omitempty"`
	Stage       int      `json:"stage"`
	Cycle       int      `json:"cycle,omitempty"`
	States      []int    `json:"states"`
	OtherStates []int    `json:"other_side_states,omitempty"`
	Reasons     []string `json:"reasons"`
	Blocked     bool     `json:"blocked"`
}

type Edge struct {
	From         int  `json:"from"`
	To           int  `json:"to"`
	Inferred     bool `json:"inferred"`
	CrossAccount bool `json:"cross_account"`
}

type Report struct {
	Decisions   []Decision         `json:"decisions,omitempty"`
	Observation *Observation       `json:"observation,omitempty"`
	Destination *Report            `json:"destination,omitempty"`
	Matches     []comparison.Match `json:"matches,omitempty"`
	Version     int                `json:"version"`
	ExitCode    int                `json:"exit_code"`
	Reasons     []string           `json:"reasons"`
	Nodes       []Node             `json:"nodes"`
	Edges       []Edge             `json:"edges"`
	ImpactRoot  int                `json:"impact_root,omitempty"`
	Impact      []int              `json:"impact"`
	Changes     []Change           `json:"changes"`
	Coverage    []Coverage         `json:"coverage"`
}

type Coverage struct {
	Type        string `json:"type"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

type Change struct {
	Type  string `json:"type"`
	Left  int    `json:"source_item,omitempty"`
	Right int    `json:"destination_item,omitempty"`
	Field string `json:"field"`
	Kind  string `json:"kind"`
}

// Blocks reports whether a finding holds a resource back from routine review.
//
//go:noinline
func Blocks(reason string) bool {
	switch reason {
	case "managed", "expected_difference", "shared", "ready_for_review", "context_only", handedOver:
		return false
	}
	return true
}

// Copies of mark, flag and any in their many callers took 52 KiB of each binary.
//
//go:noinline
func (n *Node) mark(reason string) {
	if !slices.Contains(n.Reasons, reason) {
		n.Reasons = append(n.Reasons, reason)
	}
	if Blocks(reason) {
		n.Blocked = true
	}
}

//go:noinline
func (r *Report) flag(reason string, code int) {
	if !slices.Contains(r.Reasons, reason) {
		r.Reasons = append(r.Reasons, reason)
	}
	// Missing observations take precedence over ambiguity, unsupported
	// resources and drift, even if the affected collection had no rows.
	if code == 3 || r.ExitCode != 3 && code > r.ExitCode {
		r.ExitCode = code
	}
}

// Review requires the same normalized source used by the three analyzers.
// Context-only nodes are never classified using the source's state evidence.
func Review(source inventory.Snapshot, graph relationships.Report, owners *adoption.Report, diff comparison.Report, impact string, show bool) (Report, error) {
	r, err := classify(source, graph, owners, diff, show)
	if err != nil {
		return Report{}, err
	}
	if err := r.dependencies(graph, impact); err != nil {
		return Report{}, err
	}
	r.finish()
	return r, nil
}

func classify(source inventory.Snapshot, graph relationships.Report, owners *adoption.Report, diff comparison.Report, show bool) (Report, error) {
	r := Report{Version: 1, Nodes: make([]Node, graph.Nodes.Len()), Edges: make([]Edge, 0, graph.Edges.Len()), Reasons: []string{}, Changes: []Change{}, Coverage: []Coverage{}}
	for i := range r.Nodes {
		row := &r.Nodes[i]
		*row = Node{Number: i + 1, Ownership: cmp.Or(graph.Nodes.Ownership(i), "unknown"), Dependents: graph.Nodes.Dependents(i), States: []int{}, Reasons: []string{}}
		if show {
			row.Key = graph.Nodes.Key(i)
		}
		if row.Dependents > 1 {
			row.mark("shared")
		}
		if graph.Nodes.Unresolved(i) {
			row.mark("missing_dependency")
			r.flag("missing_dependency", 3)
		}
	}
	for _, status := range graph.Coverage {
		if status != inventory.Complete {
			r.flag("insufficient_discovery", 3)
		}
	}
	sourceCount := 0
	byType := make(map[string][]int, len(source.Collections))
	for _, c := range source.Collections {
		positions := make([]int, len(c.Resources))
		byType[c.Type] = positions
		sourceCount += len(positions)
		for i, res := range c.Resources {
			id := relationships.Identity{Provider: source.Provider, Account: cmp.Or(res.OwnerAccount, source.Account), Region: source.Region, Type: c.Type, ID: res.ID}
			n, ok := graph.Nodes.Find(id.Key())
			if !ok {
				return Report{}, errors.New("source observation missing from graph")
			}
			positions[i] = n + 1
			row := &r.Nodes[n]
			row.Type = c.Type
			row.Item = i + 1
			// A direct observation elsewhere cannot make a foreign resource local.
			row.Ownership = res.Ownership
			if c.Status != inventory.Complete {
				row.mark("insufficient_discovery")
			}
			switch res.Ownership {
			case "external":
				row.mark("external")
				r.flag("external", 6)
			case "unknown":
				row.mark("unknown_ownership")
				r.flag("unknown_ownership", 6)
			}
		}
	}
	if owners == nil {
		r.flag("state_not_supplied", 3)
	} else {
		r.addOwners(*owners, byType)
	}
	r.addChanges(diff, byType)
	for i := range r.Nodes {
		n := &r.Nodes[i]
		if n.Item == 0 {
			n.mark("context_only")
			switch n.Ownership {
			case "external":
				n.mark("external")
			case "unknown":
				n.mark("unknown_ownership")
			}
			continue
		}
		if owners == nil {
			n.mark("state_not_supplied")
		}
	}
	if sourceCount == 0 {
		r.flag("no_observations", 3)
	}
	return r, nil
}

func (r *Report) finish() {
	for i := range r.Nodes {
		n := &r.Nodes[i]
		if n.Item != 0 && !n.Blocked && r.ExitCode == 0 {
			n.mark("ready_for_review")
		}
		slices.Sort(n.Reasons)
	}
	slices.Sort(r.Reasons)
}

func (r *Report) addOwners(owners adoption.Report, positions map[string][]int) {
	if owners.Unsupported > 0 {
		r.flag("unsupported", 5)
	}
	if owners.OutOfScope > 0 {
		r.flag("state_out_of_scope", 3)
	}
	for _, f := range owners.Findings {
		if f.Coverage != inventory.Complete {
			r.flag("insufficient_discovery", 3)
		}
		if f.Item == 0 {
			if f.Status == "unsupported" {
				r.flag("unsupported", 5)
				// Without owners this describes the whole type: none of its
				// rows can match state, whatever else is wrong with them.
				if len(f.Owners) == 0 {
					for _, pos := range positions[f.Type] {
						r.Nodes[pos-1].mark("unsupported")
					}
				}
			}
			if len(f.Owners) > 0 && f.Status != "unsupported" {
				r.flag("state_only", 6)
			}
			continue
		}
		n := &r.Nodes[positions[f.Type][f.Item-1]-1]
		for _, o := range f.Owners {
			if len(n.States) == 0 || n.States[len(n.States)-1] != o.State {
				n.States = append(n.States, o.State)
			}
			if o.Tainted || o.Deposed {
				n.mark("manual_migration")
				r.flag("manual_migration", 6)
			}
		}
		switch f.Status {
		case inventory.Incomplete, inventory.Denied, inventory.Unavailable:
			n.mark("insufficient_discovery")
			r.flag("insufficient_discovery", 3)
		case "unsupported":
			n.mark("unsupported")
			r.flag("unsupported", 5)
		case "duplicate_owners":
			n.mark("duplicate_ownership")
			r.flag("duplicate_ownership", 6)
		case "unmanaged":
			n.mark("review_ownership")
			r.flag("review_ownership", 2)
		case "managed":
			n.mark("managed")
		case handedOver:
			n.mark(handedOver)
		case "controller_or_external":
			n.mark("external")
			r.flag("external", 6)
		case "unknown_ownership":
			n.mark("unknown_ownership")
			r.flag("unknown_ownership", 6)
		default:
			n.mark("manual_migration")
			r.flag("manual_migration", 6)
		}
		if f.Unresolved {
			n.mark("unsupported")
			r.flag("unsupported", 5)
		}
		if f.Readiness == "blocked" {
			n.mark("manual_migration")
			r.flag("manual_migration", 6)
		}
	}
}

func (r *Report) addChanges(diff comparison.Report, positions map[string][]int) {
	for _, t := range diff.Migration {
		r.Coverage = append(r.Coverage, Coverage{Type: t.Type, Source: t.Left, Destination: t.Right})
		spec, _ := inventory.Lookup(t.Type)
		var gap string
		switch {
		case t.Left != inventory.Complete || t.Right != inventory.Complete || t.Configuration.Unobserved != 0:
			gap = "insufficient_discovery"
		case t.Compared > 0 && len(spec.Fields) == 0:
			gap = "configuration_not_observed"
		}
		if gap != "" {
			r.flag(gap, 3)
			for _, pos := range positions[t.Type] {
				r.Nodes[pos-1].mark(gap)
			}
		}
		if t.OwnershipReview > 0 {
			r.flag("ownership_review", 6)
		}
	}
	for _, f := range diff.Findings {
		r.Changes = append(r.Changes, Change{Type: f.Type, Left: f.Left, Right: f.Right, Field: f.Field, Kind: f.Kind})
		reason, code := "insufficient_discovery", 3
		switch f.Kind {
		case "ambiguous":
			reason, code = "unresolved_identity", 6
		case "drift":
			reason, code = "configuration_drift", 2
			if f.Field == "presence" && f.Right == 0 {
				reason = "missing_destination"
			}
		case "expected":
			reason, code = "expected_difference", 0
		}
		r.flag(reason, code)
		if f.Left != 0 {
			r.Nodes[positions[f.Type][f.Left-1]-1].mark(reason)
		}
	}
}
