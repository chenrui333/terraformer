// SPDX-License-Identifier: Apache-2.0

// Package relationships analyzes scoped observations without consulting a provider.
package relationships

import (
	"cmp"
	"errors"
	"iter"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/sorting"
)

type Identity struct{ Provider, Account, Region, Type, ID string }

func (i Identity) Key() string {
	var buf [128]byte
	b := buf[:0]
	for _, part := range [...]string{i.Provider, i.Account, i.Region, i.Type} {
		b = append(b, url.QueryEscape(part)...)
		b = append(b, '/')
	}
	return string(append(b, url.QueryEscape(i.ID)...))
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
	Nodes          Nodes             `json:"nodes"`
	Edges          References        `json:"edges"`
	MigrationOrder Order             `json:"migration_order"`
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
	edges    []reference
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

// Build combines independently normalized snapshots. Reject overlapping collections:
// a newer observation must not silently hide an earlier denial or conflicting edge.
func Build(snapshots []inventory.Snapshot, extra []Edge, root string, reverse bool) (Report, error) {
	return Explore(snapshots, extra, Query{Root: root, Reverse: reverse})
}

// BuildMigration keeps only what a review can treat as a prerequisite. Literal
// trust principals of roles are not resources; their typed links remain.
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
	if nodeCount > maxPositions-refCount {
		return Report{}, errors.New("inventory is too large for one graph")
	}
	coverage := map[string]string{}
	nodes := newBuilder(nodeCount)
	relations := map[string]uint32{}
	refs := make([]reference, 0, refCount)
	add := func(from uint32, e Edge) {
		to := nodes.intern(e.To)
		// A generated Secret depends on its controller, not the reverse. Keep
		// the intermediate node even when the export omits Secrets.
		if e.From.Provider == "kubernetes" && e.From.Type == "ExternalSecret.external-secrets.io" && e.To.Type == "Secret" && e.Relation == "target-secret" {
			from, to = to, from
			e.Relation = "generated-by"
		}
		relation, ok := relations[e.Relation]
		if !ok {
			relation = index32(len(relations))
			relations[e.Relation] = relation
		}
		ref := reference{from: from, to: to, label: relation << relationShift}
		if e.Inferred {
			ref.label |= flagInferred
		}
		if crossAccount(e.From, e.To) {
			ref.label |= flagCross
		}
		refs = append(refs, ref)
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
	// Targets without an account identify no node in the report.
	accountless := map[string]uint32{}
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
				idx := nodes.intern(source)
				if r.OwnerAccount == "" {
					nodes.observe(idx, r.Ownership)
				} else if nodes.Unresolved(int(idx)) {
					// A participant establishes identity, not management.
					nodes.observe(idx, "unknown")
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
				var comparison []reference
				if participantsOnly {
					comparison = make([]reference, 0, len(r.Links)+len(r.Dependencies))
				}
				emit := func(e Edge, implicitAccount bool) {
					add(idx, e)
					if !participantsOnly {
						return
					}
					// Compare an unobserved relative inference as relative, not
					// as an assertion of ownership by either participant. Keep
					// the actual scoped edges for the report.
					ref := refs[len(refs)-1]
					if implicitAccount && e.Inferred && e.To.Account == s.Account && views.lookup(e.To) == nil {
						e.To.Account = ""
						target := e.To.Key()
						to, ok := accountless[target]
						if !ok {
							to = index32(len(accountless))
							accountless[target] = to
						}
						ref.to = to
						ref.label |= flagRelative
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
					if migration && (views.membershipBacklink(source, to, l.Relation) || provenance(c.Type, r, l.Relation)) {
						continue
					}
					emit(Edge{From: source, To: to, Relation: l.Relation, Inferred: l.Inferred}, l.Account == "")
				}
				for _, id := range r.Dependencies {
					if id == "" {
						return Report{}, errors.New("missing legacy dependency ID")
					}
					if migration && from.Provider == "aws" && literal(from, r, id) {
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
					sorting.Func(comparison, reference.compare)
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
		// An unknown source becomes an unresolved node, and ends the build.
		idx := nodes.intern(e.From)
		if nodes.Unresolved(int(idx)) || !e.From.valid() || !e.To.valid() || e.Relation == "" {
			return Report{}, errors.New("invalid offline relationship")
		}
		add(idx, e)
	}

	// A producer alone cannot establish that its generated object exists.
	if generated, ok := relations["generated-by"]; ok {
		for i, ref := range refs {
			if ref.label>>relationShift == generated && nodes.Unresolved(int(ref.from)) {
				refs[i].label |= flagInferred
			}
		}
	}

	position := nodes.sort()
	root, ok := nodes.Find(q.Root)
	if q.Root != "" && !ok {
		return Report{}, errors.New("unknown graph root; use a full node key")
	}
	target, ok := nodes.Find(q.To)
	if q.To != "" && !ok {
		return Report{}, errors.New("unknown graph destination; use a full node key")
	}
	names := slices.Sorted(maps.Keys(relations))
	labels := make([]uint32, len(names))
	for i, name := range names {
		labels[relations[name]] = index32(i) << relationShift
	}
	for i, ref := range refs {
		refs[i] = reference{from: position[ref.from], to: position[ref.to], label: labels[ref.label>>relationShift] | ref.label&(1<<relationShift-1)}
	}
	// Keep evidence per relation but count each distinct dependent just once.
	sorting.Func(refs, reference.compare)
	refs = slices.Compact(refs)
	forward, back := adjacency(nodes.rows, refs)
	var selected []bool
	var path []string
	if q.Root != "" {
		neighbors := forward.all
		if q.Reverse {
			neighbors = back.all
		}
		selected, path, err = q.traverse(nodes.Nodes, index32(root), index32(target), neighbors)
		if err != nil {
			return Report{}, err
		}
	}
	if q.SharedOnly || q.UnresolvedOnly {
		selected = q.filter(nodes.rows, back, selected)
	}
	members := order(nodes.rows, forward, back, selected)
	forward.restore()
	if selected != nil {
		visible := 0
		for i, n := range nodes.rows {
			if selected[i] {
				position[i] = index32(visible)
				nodes.rows[visible] = n
				visible++
			}
		}
		clear(nodes.rows[visible:])
		nodes.rows = nodes.rows[:visible]
		refs = slices.DeleteFunc(refs, func(e reference) bool { return !selected[e.from] || !selected[e.to] })
		for i := range refs {
			refs[i].from, refs[i].to = position[refs[i].from], position[refs[i].to]
		}
		for i, m := range members {
			members[i] = position[m>>memberShift]<<memberShift | m&(1<<memberShift-1)
		}
	}
	return Report{Version: 1, Coverage: coverage, Nodes: nodes.Nodes, Edges: References{nodes.Nodes, names, refs}, MigrationOrder: Order{nodes.Nodes, members}, Path: path}, nil
}

// provenance reports a link that says only where a finished snapshot came from.
// AWS keeps the snapshot when its database or the original copy is deleted.
func provenance(kind string, r *inventory.Resource, relation string) bool {
	return (relation == "snapshot-of" || relation == "copy-source") && (kind == "aws_db_snapshot" || kind == "aws_db_cluster_snapshot") &&
		r.Config["status"] == "available"
}

// literal reports a scalar dependency that is not a prerequisite. A review
// follows the typed trust links, and nobody can scan a service principal, an
// account root or a wildcard. Older inventories may name a trusted role only here.
// The scalar references of a snapshot name what it was copied from.
func literal(from Identity, r *inventory.Resource, id string) bool {
	if from.Type != "aws_iam_role" {
		return provenance(from.Type, r, "copy-source")
	}
	link, ok := inventory.TrustLink(id)
	return !ok || slices.ContainsFunc(r.Links, func(l inventory.Link) bool {
		return l.Relation == link.Relation && l.Type == link.Type && l.ID == link.ID && cmp.Or(l.Account, from.Account) == link.Account
	})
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

// Each node's edges occupy one contiguous range, even for high fan-in.
// Positions are sorted node indexes, never snapshot insertion order.
//
// outgoing reads the sorted references themselves, so that several relations
// between two nodes repeat the target.
type outgoing struct {
	offsets []uint32
	refs    []reference
}

func (o outgoing) at(v uint32) []reference {
	return o.refs[o.offsets[v]:o.offsets[v+1]]
}

func (o outgoing) all(v uint32) iter.Seq[uint32] {
	return func(yield func(uint32) bool) {
		for _, ref := range o.at(v) {
			if !yield(ref.to) {
				return
			}
		}
	}
}

// restore undoes the reuse of the sources by incoming.
func (o outgoing) restore() {
	for v := range len(o.offsets) - 1 {
		from := index32(v)
		for i := range o.at(from) {
			o.at(from)[i].from = from
		}
	}
}

// incoming lists each distinct source once. A dense graph has several edges for
// each node, so the lists take no memory of their own: outgoing's offsets
// already tell the source of each reference, and refs[i].from is entry i here.
type incoming struct {
	offsets []uint32
	refs    []reference
}

func (a incoming) at(v uint32) []reference {
	return a.refs[a.offsets[v]:a.offsets[v+1]]
}

func (a incoming) all(v uint32) iter.Seq[uint32] {
	return func(yield func(uint32) bool) {
		for _, ref := range a.at(v) {
			if !yield(ref.from) {
				return
			}
		}
	}
}

// adjacency overwrites the source of each reference until restore.
func adjacency(nodes []node, refs []reference) (outgoing, incoming) {
	forward := outgoing{make([]uint32, len(nodes)+1), refs}
	back := incoming{make([]uint32, len(nodes)+1), refs}
	for i, e := range refs {
		// References already sort by source, then target.
		forward.offsets[e.from+1]++
		if i > 0 && refs[i-1].from == e.from && refs[i-1].to == e.to {
			continue
		}
		back.offsets[e.to]++
		if e.from != e.to {
			nodes[e.to].dependents++
		}
	}
	total := uint32(0)
	for i := range nodes {
		forward.offsets[i+1] += forward.offsets[i]
		total += back.offsets[i]
		back.offsets[i] = total
	}
	back.offsets[len(nodes)] = total
	// Reverse offsets currently hold exclusive ends. Fill backwards to
	// leave start offsets and preserve ascending source order.
	for v := range slices.Backward(nodes) {
		from := index32(v)
		edges := forward.at(from)
		for i, e := range slices.Backward(edges) {
			if i == 0 || edges[i-1].to != e.to {
				back.offsets[e.to]--
				refs[back.offsets[e.to]].from = from
			}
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
func order(nodes []node, forward outgoing, back incoming, selected []bool) []uint32 {
	visited := make([]bool, len(nodes))
	finish := make([]uint32, 0, len(nodes))
	type frame struct {
		id   uint32
		next int
	}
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
		stack = append(stack, frame{id: index32(v)})
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			adj := back.at(top.id)
			if top.next == len(adj) {
				finish = append(finish, top.id)
				stack = stack[:len(stack)-1]
				continue
			}
			w := adj[top.next].from
			top.next++
			if !visited[w] {
				visited[w] = true
				stack = append(stack, frame{id: w})
			}
		}
	}

	// Clear each mark on assignment.
	members := make([]uint32, 0, visible)
	var component []uint32
	for _, v := range slices.Backward(finish) {
		if !visited[v] {
			continue
		}
		visited[v] = false
		component = append(component[:0], v)
		start := len(members)
		for i := 0; i < len(component); i++ {
			id := component[i]
			if nodes[id].status&flagUnresolved == 0 && (selected == nil || selected[id]) {
				members = append(members, id<<memberShift)
			}
			for _, ref := range forward.at(id) {
				if visited[ref.to] {
					visited[ref.to] = false
					component = append(component, ref.to)
				}
			}
		}
		if len(members) > start {
			group := members[start:]
			// Positions sort like the keys that they stand for.
			slices.Sort(group)
			if len(component) > 1 || slices.ContainsFunc(forward.at(v), func(ref reference) bool { return ref.to == v }) {
				group[0] |= flagCycle
			}
			group[len(group)-1] |= flagLast
		}
	}
	return members
}
