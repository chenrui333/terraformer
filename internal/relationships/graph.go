// SPDX-License-Identifier: Apache-2.0

// Package relationships analyzes scoped observations without consulting a provider.
package relationships

import (
	"cmp"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
)

type Identity struct{ Provider, Account, Region, Type, ID string }

func (i Identity) Key() string {
	return url.QueryEscape(i.Provider) + "/" + url.QueryEscape(i.Account) + "/" + url.QueryEscape(i.Region) + "/" + url.QueryEscape(i.Type) + "/" + url.QueryEscape(i.ID)
}

func (i Identity) valid() bool {
	return i.Provider != "" && i.Account != "" && i.Region != "" && i.Type != "" && i.ID != ""
}

// Edge supplies a fully scoped relationship from an offline adapter.
type Edge struct {
	From, To Identity
	Relation string
	Inferred bool
}

type Node struct {
	Key        string `json:"key"`
	Ownership  string `json:"ownership,omitempty"`
	Unresolved bool   `json:"unresolved"`
	Dependents int    `json:"dependents"`
}

type Reference struct {
	From         string `json:"from"`
	To           string `json:"to"`
	Relation     string `json:"relation"`
	Inferred     bool   `json:"inferred"`
	CrossAccount bool   `json:"cross_account"`
}

type Group struct {
	Members []string `json:"members"`
	Cycle   bool     `json:"cycle"`
}

type Report struct {
	Version        int               `json:"version"`
	Coverage       map[string]string `json:"coverage"`
	Nodes          []Node            `json:"nodes"`
	Edges          []Reference       `json:"edges"`
	MigrationOrder []Group           `json:"migration_order"`
}

// A participant's observation changes the key only in that exact view. Do not
// search other accounts for a same-named target when a link is unresolved.
type owners map[Identity]string

func (o owners) resolve(id Identity) Identity {
	if owner, ok := o[id]; ok {
		id.Account = owner
	}
	return id
}

type observation struct {
	resource   *inventory.Resource
	start, end int
}

func ownerIndex(snapshots []inventory.Snapshot) (owners, map[Identity]observation, error) {
	aliases := owners{}
	shared := map[Identity]observation{}
	for _, s := range snapshots {
		if s.Provider != "aws" {
			continue
		}
		for _, c := range s.Collections {
			for i := range c.Resources {
				r := &c.Resources[i]
				if r.OwnerAccount == "" {
					continue
				}
				id := Identity{Provider: s.Provider, Account: s.Account, Region: s.Region, Type: c.Type, ID: r.ID}
				aliases[id] = r.OwnerAccount
				id.Account = r.OwnerAccount
				shared[id] = observation{}
			}
		}
	}
	for id := range shared {
		if _, ok := aliases[id]; ok {
			return nil, nil, errors.New("conflicting inventory owner accounts")
		}
	}
	return aliases, shared, nil
}

// Snapshot normalization sorts each collection by ID. Only index the
// collections; do not duplicate the entire inventory for shared lookups.
type sharedViews map[Identity][]inventory.Resource

func (views sharedViews) lookup(id Identity) *inventory.Resource {
	key := id.ID
	id.ID = ""
	rows := views[id]
	i, ok := slices.BinarySearchFunc(rows, key, func(row inventory.Resource, key string) int {
		return cmp.Compare(row.ID, key)
	})
	if !ok {
		return nil
	}
	return &rows[i]
}

// Only matching inferred references may use the owner's view. A local
// observation or an explicit foreign owner is stronger than that inference.
func (views sharedViews) relativeTarget(id Identity, owner string) Identity {
	target := id
	target.Account = owner
	if local := views.lookup(id); local != nil {
		managed := func(r *inventory.Resource) bool {
			return r != nil && r.OwnerAccount == "" && r.Ownership == "external" && slices.Contains(r.Evidence, "provider-managed")
		}
		if !managed(local) || !managed(views.lookup(target)) {
			return id
		}
	}
	return target
}

func compareReference(a, b Reference) int {
	if n := cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Relation, b.Relation)); n != 0 {
		return n
	}
	if a.Inferred == b.Inferred {
		return 0
	}
	if a.Inferred {
		return 1
	}
	return -1
}

// Build combines independently normalized snapshots. Reject overlapping collections:
// a newer observation must not silently hide an earlier denial or conflicting edge.
func Build(snapshots []inventory.Snapshot, extra []Edge, root string, reverse bool) (Report, error) {
	if len(snapshots) == 0 || reverse && root == "" {
		return Report{}, errors.New("graph needs inventory input and reverse traversal needs a root")
	}
	aliases, shared, err := ownerIndex(snapshots)
	if err != nil {
		return Report{}, err
	}
	coverage := map[string]string{}
	nodes := map[string]Node{}
	refs := []Reference{}
	add := func(from string, e Edge) {
		to := e.To.Key()
		if _, ok := nodes[to]; !ok {
			nodes[to] = Node{Key: to, Unresolved: true}
		}
		// A generated Secret depends on its controller, not the reverse. Keep
		// the intermediate node even when the export omits Secrets.
		if e.From.Provider == "kubernetes" && e.From.Type == "ExternalSecret.external-secrets.io" && e.To.Type == "Secret" && e.Relation == "target-secret" {
			from, to = to, from
			e.Relation = "generated-by"
		}
		refs = append(refs, Reference{From: from, To: to, Relation: e.Relation, Inferred: e.Inferred, CrossAccount: crossAccount(e.From, e.To)})
	}
	views := sharedViews{}
	if len(shared) != 0 {
		for _, s := range snapshots {
			if s.Provider == "aws" {
				for _, c := range s.Collections {
					views[Identity{Provider: s.Provider, Account: s.Account, Region: s.Region, Type: c.Type}] = c.Resources
				}
			}
		}
	}
	for _, s := range snapshots {
		for _, c := range s.Collections {
			from := Identity{Provider: s.Provider, Account: s.Account, Region: s.Region, Type: c.Type}
			scope := strings.TrimSuffix(from.Key(), "/")
			if _, ok := coverage[scope]; ok {
				return Report{}, errors.New("overlapping inventory collections")
			}
			coverage[scope] = c.Status
			for i := range c.Resources {
				r := &c.Resources[i]
				from.ID = r.ID
				source := aliases.resolve(from)
				key := source.Key()
				if r.OwnerAccount == "" {
					nodes[key] = Node{Key: key, Ownership: r.Ownership}
				} else if n, ok := nodes[key]; !ok || n.Unresolved {
					// A participant establishes identity, not management.
					nodes[key] = Node{Key: key, Ownership: "unknown"}
				}
				start := len(refs)
				var owner *inventory.Resource
				var relative map[inventory.Link]bool
				if r.OwnerAccount != "" {
					owner = views.lookup(source)
					if owner != nil && len(r.Links) != 0 {
						relative = make(map[inventory.Link]bool)
						for _, l := range owner.Links {
							if l.Account == "" && l.Inferred {
								relative[l] = true
							}
						}
					}
				}
				for _, l := range r.Links {
					to := Identity{Provider: s.Provider, Account: cmp.Or(l.Account, s.Account), Region: cmp.Or(l.Region, s.Region), Type: l.Type, ID: l.ID}
					if s.Provider == "kubernetes" && strings.HasPrefix(l.Type, "aws_") {
						if l.Account == "" || l.Region == "" {
							return Report{}, errors.New("cluster AWS link needs explicit account and region")
						}
						to.Provider = "aws"
					}
					if l.Account == "" {
						if relative[l] {
							to = views.relativeTarget(to, source.Account)
						}
						to = aliases.resolve(to)
					}
					add(key, Edge{From: source, To: to, Relation: l.Relation, Inferred: l.Inferred})
				}
				for _, id := range r.Dependencies {
					if id == "" {
						return Report{}, errors.New("missing legacy dependency ID")
					}
					e := legacy(from, id)
					e.From = source
					if owner != nil && from.Type != "aws_iam_role" {
						if _, ok := slices.BinarySearch(owner.Dependencies, id); ok {
							e.To = views.relativeTarget(e.To, source.Account)
						}
					}
					e.To = aliases.resolve(e.To)
					add(key, e)
				}
				// Compare normalized outgoing references, not the spelling of
				// their relative scopes. Ownership evidence is view-specific.
				if prior, ok := shared[source]; ok {
					edges := refs[start:]
					slices.SortFunc(edges, compareReference)
					edges = slices.Compact(edges)
					if p := prior.resource; p != nil {
						if p.Name != r.Name || !maps.Equal(p.Config, r.Config) || !slices.Equal(refs[prior.start:prior.end], edges) {
							return Report{}, errors.New("conflicting observations of a shared resource")
						}
						refs = refs[:start]
					} else {
						refs = refs[:start+len(edges)]
						shared[source] = observation{resource: r, start: start, end: len(refs)}
					}
				}
			}
		}
	}
	for _, e := range extra {
		e.From = aliases.resolve(e.From)
		key := e.From.Key()
		n, ok := nodes[key]
		if !ok || n.Unresolved || !e.From.valid() || !e.To.valid() || e.Relation == "" {
			return Report{}, errors.New("invalid offline relationship")
		}
		add(key, e)
	}
	if _, ok := nodes[root]; root != "" && !ok {
		return Report{}, errors.New("unknown graph root; use a full node key")
	}

	// A producer alone cannot establish that its generated object exists.
	for i, ref := range refs {
		if ref.Relation == "generated-by" && nodes[ref.From].Unresolved {
			refs[i].Inferred = true
		}
	}

	// Keep evidence per relation but count each distinct dependent just once.
	slices.SortFunc(refs, compareReference)
	refs = slices.Compact(refs)
	forward, back := map[string][]string{}, map[string][]string{}
	for i, e := range refs {
		if i > 0 && refs[i-1].From == e.From && refs[i-1].To == e.To {
			continue
		}
		forward[e.From] = append(forward[e.From], e.To)
		back[e.To] = append(back[e.To], e.From)
		if e.From != e.To {
			n := nodes[e.To]
			n.Dependents++
			nodes[e.To] = n
		}
	}

	if root != "" {
		adj := forward
		if reverse {
			adj = back
		}
		seen := reachable(root, adj)
		for k := range nodes {
			if !seen[k] {
				delete(nodes, k)
			}
		}
		refs = slices.DeleteFunc(refs, func(e Reference) bool { return !seen[e.From] || !seen[e.To] })
	}
	list := make([]Node, 0, len(nodes))
	for _, n := range nodes {
		list = append(list, n)
	}
	slices.SortFunc(list, func(a, b Node) int { return cmp.Compare(a.Key, b.Key) })
	return Report{Version: 1, Coverage: coverage, Nodes: list, Edges: refs, MigrationOrder: order(list, forward, back)}, nil
}

func crossAccount(from, to Identity) bool {
	if from.Provider == to.Provider {
		return from.Account != to.Account
	}
	if from.Provider == "kubernetes" && to.Provider == "aws" {
		// The cluster key is the full EKS ARN, not an AWS account number.
		parts := strings.SplitN(from.Account, ":", 6)
		return len(parts) == 6 && parts[0] == "arn" && parts[2] == "eks" && parts[4] != "" && parts[4] != to.Account
	}
	return false
}

func reachable(root string, adj map[string][]string) map[string]bool {
	seen := map[string]bool{root: true}
	stack := []string{root}
	for len(stack) > 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, w := range adj[v] {
			if seen[w] {
				continue
			}
			seen[w] = true
			stack = append(stack, w)
		}
	}
	return seen
}

// Only the original reader contracts establish a type. Never join arbitrary
// strings by display name or infer an IAM role's path from its name.
func legacy(from Identity, id string) Edge {
	to := from
	to.ID = id
	to.Type = ""
	if from.Provider == "aws" {
		switch from.Type {
		case "aws_subnet", "aws_security_group":
			to.Type = "aws_vpc"
		case "aws_db_instance":
			to.Type = "aws_rds_cluster"
		case "aws_iam_role":
			parts := strings.SplitN(id, ":", 6)
			if len(parts) == 6 && parts[0] == "arn" && parts[2] == "iam" && parts[4] != "" {
				to.Account = parts[4]
			}
		}
	}
	return Edge{From: from, To: to, Relation: "legacy", Inferred: true}
}

// Iterative Kosaraju with the reverse graph first gives dependency-first
// components. An unresolved intermediary still constrains its consumers.
func order(nodes []Node, forward, back map[string][]string) []Group {
	unseen := map[string]bool{}
	var unresolved map[string]bool
	for _, n := range nodes {
		unseen[n.Key] = true
		if n.Unresolved {
			if unresolved == nil {
				unresolved = make(map[string]bool)
			}
			unresolved[n.Key] = true
		}
	}
	finish := make([]string, 0, len(unseen))
	type frame struct {
		key  string
		next int
	}
	var stack []frame
	for _, n := range nodes {
		if !unseen[n.Key] {
			continue
		}
		unseen[n.Key] = false
		stack = append(stack, frame{key: n.Key})
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			adj := back[top.key]
			if top.next == len(adj) {
				finish = append(finish, top.key)
				stack = stack[:len(stack)-1]
				continue
			}
			w := adj[top.next]
			top.next++
			if unseen[w] {
				unseen[w] = false
				stack = append(stack, frame{key: w})
			}
		}
	}

	// Every observed node is now marked false. Delete it when assigned to a group.
	groups := []Group{}
	slices.Reverse(finish)
	for _, v := range finish {
		if _, ok := unseen[v]; !ok {
			continue
		}
		delete(unseen, v)
		members := []string{v}
		// The frontier grows as new members are discovered.
		for i := 0; i < len(members); i++ {
			for _, w := range forward[members[i]] {
				if _, ok := unseen[w]; ok {
					delete(unseen, w)
					members = append(members, w)
				}
			}
		}
		cycle := len(members) > 1 || slices.Contains(forward[v], v)
		if unresolved != nil {
			members = slices.DeleteFunc(members, func(k string) bool { return unresolved[k] })
		}
		if len(members) > 0 {
			slices.Sort(members)
			groups = append(groups, Group{Members: members, Cycle: cycle})
		}
	}
	return groups
}
