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
	Path           []string          `json:"path,omitempty"`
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
	resource *inventory.Resource
	edges    []Reference
	multiple bool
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
				_, repeated := shared[id]
				shared[id] = observation{multiple: repeated}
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
	return Explore(snapshots, extra, Query{Root: root, Reverse: reverse})
}

// BuildMigration treats the first snapshot as the comparison source. Its
// trust principals are compared as literals, not as untyped resources.
// Typed links and dependencies from context remain part of the review.
func BuildMigration(snapshots []inventory.Snapshot) (Report, error) {
	return build(snapshots, nil, Query{}, true)
}

func build(snapshots []inventory.Snapshot, extra []Edge, q Query, migration bool) (Report, error) {
	if len(snapshots) == 0 || q.Reverse && q.Root == "" {
		return Report{}, errors.New("graph needs inventory input and reverse traversal needs a root")
	}
	if err := inventory.CheckAWSScopes(snapshots...); err != nil {
		return Report{}, err
	}
	aliases, shared, err := ownerIndex(snapshots)
	if err != nil {
		return Report{}, err
	}
	// Size from observations, not possible pairs. Aliases and missing
	// endpoints can make the final node count smaller or larger.
	nodeCount, refCount := 0, len(extra)
	for _, s := range snapshots {
		for _, c := range s.Collections {
			nodeCount += len(c.Resources)
			for i := range c.Resources {
				r := &c.Resources[i]
				refCount += len(r.Links) + len(r.Dependencies)
			}
		}
	}
	coverage := map[string]string{}
	index := make(map[string]int, nodeCount)
	nodes := make([]Node, 0, nodeCount)
	intern := func(key string) int {
		if i, ok := index[key]; ok {
			return i
		}
		i := len(nodes)
		index[key] = i
		nodes = append(nodes, Node{Key: key, Unresolved: true})
		return i
	}
	refs := make([]Reference, 0, refCount)
	add := func(from string, e Edge) {
		target := intern(e.To.Key())
		to := nodes[target].Key
		// A generated Secret depends on its controller, not the reverse. Keep
		// the intermediate node even when the export omits Secrets.
		if e.From.Provider == "kubernetes" && e.From.Type == "ExternalSecret.external-secrets.io" && e.To.Type == "Secret" && e.Relation == "target-secret" {
			from, to = to, from
			e.Relation = "generated-by"
		}
		refs = append(refs, Reference{From: from, To: to, Relation: e.Relation, Inferred: e.Inferred, CrossAccount: crossAccount(e.From, e.To)})
	}
	views := sharedViews{}
	if migration || len(shared) != 0 {
		for _, s := range snapshots {
			if s.Provider == "aws" {
				for _, c := range s.Collections {
					views[Identity{Provider: s.Provider, Account: s.Account, Region: s.Region, Type: c.Type}] = c.Resources
				}
			}
		}
	}
	for snapshot, s := range snapshots {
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
				idx := intern(source.Key())
				key := nodes[idx].Key
				if r.OwnerAccount == "" {
					nodes[idx] = Node{Key: key, Ownership: r.Ownership}
				} else if nodes[idx].Unresolved {
					// A participant establishes identity, not management.
					nodes[idx] = Node{Key: key, Ownership: "unknown"}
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
				prior, isShared := shared[source]
				participantsOnly := prior.multiple && r.OwnerAccount != "" && owner == nil
				var comparison []Reference
				if participantsOnly {
					comparison = make([]Reference, 0, len(r.Links)+len(r.Dependencies))
				}
				emit := func(e Edge, implicitAccount bool) {
					add(key, e)
					if !participantsOnly {
						return
					}
					// Compare an unobserved relative inference as relative, not
					// as an assertion of ownership by either participant. Keep
					// the actual scoped edges for the report.
					ref := refs[len(refs)-1]
					if implicitAccount && e.Inferred && e.To.Account == s.Account && views.lookup(e.To) == nil {
						e.To.Account = ""
						ref.To = e.To.Key()
					}
					comparison = append(comparison, ref)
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
					if migration && views.membershipBacklink(source, to, l.Relation) {
						continue
					}
					emit(Edge{From: source, To: to, Relation: l.Relation, Inferred: l.Inferred}, l.Account == "")
				}
				for _, id := range r.Dependencies {
					if id == "" {
						return Report{}, errors.New("missing legacy dependency ID")
					}
					if migration && snapshot == 0 && from.Provider == "aws" && from.Type == "aws_iam_role" {
						continue
					}
					e := legacy(from, id)
					e.From = source
					if owner != nil && from.Type != "aws_iam_role" {
						if _, ok := slices.BinarySearch(owner.Dependencies, id); ok {
							e.To = views.relativeTarget(e.To, source.Account)
						}
					}
					e.To = aliases.resolve(e.To)
					// Only the original scalar reader contracts establish an
					// exact type. Never upgrade an inferred Link by its label.
					if migration && e.To.Type != "" && len(r.Dependencies) == 1 && views.lookup(e.To) != nil {
						e.Inferred = slices.ContainsFunc(r.Links, func(l inventory.Link) bool {
							return l.Type == e.To.Type && (l.Relation == "vpc" || l.Relation == "cluster")
						})
					}
					emit(e, from.Type != "aws_iam_role")
				}
				if isShared {
					if !participantsOnly {
						comparison = refs[start:]
					}
					slices.SortFunc(comparison, compareReference)
					comparison = slices.Compact(comparison)
					if p := prior.resource; p != nil {
						if p.Name != r.Name || !maps.Equal(p.Config, r.Config) || !slices.Equal(prior.edges, comparison) {
							return Report{}, errors.New("conflicting observations of a shared resource")
						}
						if !participantsOnly {
							refs = refs[:start]
						}
					} else {
						if !participantsOnly {
							refs = refs[:start+len(comparison)]
						}
						prior.resource, prior.edges = r, comparison
						shared[source] = prior
					}
				}
			}
		}
	}
	for _, e := range extra {
		e.From = aliases.resolve(e.From)
		key := e.From.Key()
		idx, ok := index[key]
		if !ok || nodes[idx].Unresolved || !e.From.valid() || !e.To.valid() || e.Relation == "" {
			return Report{}, errors.New("invalid offline relationship")
		}
		add(key, e)
	}
	if _, ok := index[q.Root]; q.Root != "" && !ok {
		return Report{}, errors.New("unknown graph root; use a full node key")
	}
	if _, ok := index[q.To]; q.To != "" && !ok {
		return Report{}, errors.New("unknown graph destination; use a full node key")
	}

	// A producer alone cannot establish that its generated object exists.
	for i, ref := range refs {
		if ref.Relation == "generated-by" && nodes[index[ref.From]].Unresolved {
			refs[i].Inferred = true
		}
	}

	// Keep evidence per relation but count each distinct dependent just once.
	slices.SortFunc(refs, compareReference)
	refs = slices.Compact(refs)
	slices.SortFunc(nodes, func(a, b Node) int { return cmp.Compare(a.Key, b.Key) })
	for i := range nodes {
		index[nodes[i].Key] = i
	}
	forward, back := adjacency(nodes, refs, index)
	var selected []bool
	var path []string
	if q.Root != "" {
		adj := forward
		if q.Reverse {
			adj = back
		}
		selected, path, err = q.traverse(nodes, index, adj)
		if err != nil {
			return Report{}, err
		}
	}
	if q.SharedOnly || q.UnresolvedOnly {
		selected = q.filter(nodes, back, selected)
	}
	if selected != nil {
		refs = slices.DeleteFunc(refs, func(e Reference) bool { return !selected[index[e.From]] || !selected[index[e.To]] })
	}
	groups := order(nodes, forward, back, selected)
	if selected != nil {
		nodes = slices.DeleteFunc(nodes, func(n Node) bool { return !selected[index[n.Key]] })
	}
	return Report{Version: 1, Coverage: coverage, Nodes: nodes, Edges: refs, MigrationOrder: groups, Path: path}, nil
}

// A parent's member list is not a prerequisite when the member already
// depends on the parent. ElastiCache creates a global group from an existing
// primary, so that pair has the opposite ordering. A transit gateway creates
// its default route table, and no table can exist before its gateway, so the
// gateway's default setting is the back-reference. Keep unmatched links.
func (views sharedViews) membershipBacklink(from, to Identity, relation string) bool {
	if from.Provider != "aws" || from.Account != to.Account {
		return false
	}
	var reverse string
	switch {
	case from.Type == "aws_rds_cluster" && to.Type == "aws_rds_cluster_instance" && from.Region == to.Region:
		reverse = "cluster"
	case from.Type == "aws_rds_global_cluster" && to.Type == "aws_rds_cluster":
		reverse = "global-cluster"
	case from.Type == "aws_ec2_transit_gateway" && to.Type == "aws_ec2_transit_gateway_route_table" && from.Region == to.Region && (relation == "default-association" || relation == "default-propagation"):
		reverse = "gateway"
	case from.Type == "aws_elasticache_replication_group" && to.Type == "aws_elasticache_cluster" && from.Region == to.Region && relation == "member":
		reverse = "replication-group"
	case from.Type == "aws_elasticache_global_replication_group" && to.Type == "aws_elasticache_replication_group" && (relation == "secondary" || relation == "member"):
		reverse = "global-group"
	case from.Type == "aws_elasticache_replication_group" && to.Type == "aws_elasticache_global_replication_group" && relation == "global-group":
		reverse = "primary"
	default:
		return false
	}
	if (reverse == "cluster" || reverse == "global-cluster") && relation != "reader" && relation != "writer" && relation != "member" {
		return false
	}
	target := views.lookup(to)
	return target != nil && slices.ContainsFunc(target.Links, func(link inventory.Link) bool {
		return link.Relation == reverse && link.Type == from.Type && link.ID == from.ID &&
			cmp.Or(link.Account, to.Account) == from.Account && cmp.Or(link.Region, to.Region) == from.Region
	})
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

// Each node's neighbors occupy one contiguous range, even for high fan-in.
// Positions are sorted node indexes, never snapshot insertion order.
type neighbors struct {
	offsets []int
	ids     []int
}

func (a neighbors) at(v int) []int {
	return a.ids[a.offsets[v]:a.offsets[v+1]]
}

func adjacency(nodes []Node, refs []Reference, index map[string]int) (neighbors, neighbors) {
	forward := neighbors{make([]int, len(nodes)+1), make([]int, 0, len(refs))}
	back := neighbors{offsets: make([]int, len(nodes)+1)}
	for i, e := range refs {
		if i > 0 && refs[i-1].From == e.From && refs[i-1].To == e.To {
			continue
		}
		from, to := index[e.From], index[e.To]
		// References already sort by source, then target.
		forward.ids = append(forward.ids, to)
		forward.offsets[from+1]++
		back.offsets[to]++
		if from != to {
			nodes[to].Dependents++
		}
	}
	for i := range nodes {
		forward.offsets[i+1] += forward.offsets[i]
		back.offsets[i+1] += back.offsets[i]
	}
	// Reverse offsets currently hold exclusive ends. Fill backwards to
	// leave start offsets and preserve ascending source order.
	back.ids = make([]int, len(forward.ids))
	for from := len(nodes) - 1; from >= 0; from-- {
		for _, to := range forward.at(from) {
			back.offsets[to]--
			back.ids[back.offsets[to]] = from
		}
	}
	return forward, back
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
// components. Hidden and unresolved intermediaries still constrain their
// consumers, so project the selection only when emitting component members.
func order(nodes []Node, forward, back neighbors, selected []bool) []Group {
	visited := make([]bool, len(nodes))
	finish := make([]int, 0, len(nodes))
	type frame struct{ id, next int }
	var stack []frame
	visible := 0
	for v := range nodes {
		if selected == nil || selected[v] {
			visible++
		}
		if visited[v] {
			continue
		}
		visited[v] = true
		stack = append(stack, frame{id: v})
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			adj := back.at(top.id)
			if top.next == len(adj) {
				finish = append(finish, top.id)
				stack = stack[:len(stack)-1]
				continue
			}
			w := adj[top.next]
			top.next++
			if !visited[w] {
				visited[w] = true
				stack = append(stack, frame{id: w})
			}
		}
	}

	// Clear each mark on assignment.
	groups := make([]Group, 0, visible)
	keys := make([]string, 0, visible)
	var component []int
	for _, v := range slices.Backward(finish) {
		if !visited[v] {
			continue
		}
		visited[v] = false
		component = append(component[:0], v)
		start := len(keys)
		for i := 0; i < len(component); i++ {
			id := component[i]
			if !nodes[id].Unresolved && (selected == nil || selected[id]) {
				keys = append(keys, nodes[id].Key)
			}
			for _, w := range forward.at(id) {
				if visited[w] {
					visited[w] = false
					component = append(component, w)
				}
			}
		}
		if len(keys) > start {
			cycle := len(component) > 1 || slices.Contains(forward.at(v), v)
			// Appending to one group must not overwrite the next group.
			members := keys[start:len(keys):len(keys)]
			slices.Sort(members)
			groups = append(groups, Group{Members: members, Cycle: cycle})
		}
	}
	return groups
}
