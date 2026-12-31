// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/url"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// Claim identifies one finding that the rest of a report only aggregates,
// such as each owner behind a single duplicate_ownership reason. Only private
// reports carry claims. Two claims with one Subject are the same finding only
// if they agree on Detail. Detail is empty if the finding cannot be verified,
// for example because its state has no lineage.
type Claim struct {
	Reason  string `json:"reason"`
	Node    int    `json:"node,omitempty"`
	Subject string `json:"subject"`
	Detail  string `json:"detail,omitempty"`
}

// maxClaims bounds one side of a private report to roughly 15 MB of claims.
const maxClaims = 100_000

func (o *Observation) record(claims []Claim) {
	if len(claims) > maxClaims {
		o.ClaimsOmitted = len(claims)
		return
	}
	o.Claims = claims
}

// Reason returns the finding that a comparison row leaves on one side, or ""
// for an expected difference.
func (c Change) Reason(destination bool) string {
	switch c.Kind {
	case "ambiguous":
		return "unresolved_identity"
	case "unknown":
		return "insufficient_discovery"
	case "drift":
		if destination && c.Left == 0 {
			return "unexpected_destination"
		}
		if !destination && c.Field == "presence" && c.Right == 0 {
			return "missing_destination"
		}
		return "configuration_drift"
	}
	return ""
}

// digest makes findings comparable. It is not anonymous: anyone can confirm a
// guessed identifier, so claims stay as private as the rest of the report.
func digest(parts ...string) string {
	h := sha256.New()
	var size [8]byte
	for _, part := range parts {
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		h.Write(size[:])
		h.Write([]byte(part))
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// claimList merges findings that nothing distinguishes, so that every claim is
// unique and a change in their number still shows.
type claimList map[Claim][]string

//go:noinline
func (l claimList) add(reason string, n *Node, subject, detail string) {
	c := Claim{Reason: reason, Subject: subject}
	if n != nil {
		c.Node = n.Number
	}
	l[c] = append(l[c], detail)
}

func (l claimList) sorted() []Claim {
	claims := make([]Claim, 0, len(l))
	for c, details := range l {
		slices.Sort(details)
		if details[0] != "" {
			c.Detail = digest(details...)
		}
		claims = append(claims, c)
	}
	sorting.Func(claims, func(a, b Claim) int {
		return cmp.Or(cmp.Compare(a.Reason, b.Reason), cmp.Compare(a.Node, b.Node), cmp.Compare(a.Subject, b.Subject))
	})
	return claims
}

func (r *Report) claims(snapshot inventory.Snapshot, graph relationships.Report, owners *adoption.Report, diff comparison.Report, destination bool) []Claim {
	list := make(claimList)
	for scope, status := range graph.Coverage {
		if status != inventory.Complete {
			list.add("insufficient_discovery", nil, digest("coverage", scope), status)
		}
	}
	nodes := r.positions()
	if owners != nil {
		list.addOwners(owners, nodes)
	}
	list.addManagers(snapshot, nodes)
	for _, f := range diff.Findings {
		// The source owns every row that has no node on the destination only.
		if f.Detail() == "" || destination != (f.Left == 0 && f.Right != 0) {
			continue
		}
		item := f.Left
		if destination {
			item = f.Right
		}
		reason := Change{Type: f.Type, Left: f.Left, Right: f.Right, Field: f.Field, Kind: f.Kind}.Reason(destination)
		if reason == "" {
			continue
		}
		subject := digest("comparison", f.Type, f.Field, f.Detail())
		n := nodes[position{f.Type, item}]
		if n != nil {
			// The absent endpoint or the relationships behind it may change.
			subject = digest("comparison", f.Type, f.Field, f.Kind, f.Reason, n.Key)
		}
		list.add(reason, n, subject, f.Detail())
	}
	if !destination {
		for i := range diff.Migration {
			if gap := diff.Migration[i].Unobserved(); gap != "" {
				list.add("insufficient_discovery", nil, digest("unobserved", diff.Migration[i].Type), gap)
			}
		}
	}
	return list.sorted()
}

// Counterparts tells which mapped source resource a destination is missing.
type Counterparts struct {
	report  *Report
	details map[int]string // of the claims, by destination node
}

// Counterparts reads the claims once.
func (r *Report) Counterparts() Counterparts {
	c := Counterparts{r, make(map[int]string)}
	if o := r.Destination.Observation; o != nil {
		for i := range o.Claims {
			if claim := &o.Claims[i]; claim.Reason == "unexpected_destination" {
				c.details[claim.Node] = claim.Detail
			}
		}
	}
	return c
}

// Missing reports whether a finding on a destination node says that this very
// source resource is its missing counterpart. A mapping can name another one by
// now, and only the claims still show that.
func (c Counterparts) Missing(source string, n *Node) bool {
	detail := c.details[n.Number]
	if detail == "" || c.report.Observation == nil {
		return false
	}
	end := func(o *Observation, key string) (id, owner string) {
		parts := strings.Split(key, "/")
		if len(parts) != 5 {
			return "", ""
		}
		id, err := url.QueryUnescape(parts[4])
		if err != nil || parts[1] == o.Account {
			return id, ""
		}
		return id, parts[1]
	}
	left, leftOwner := end(c.report.Observation, source)
	right, rightOwner := end(c.report.Destination.Observation, n.Key)
	return left != "" && right != "" && detail == digest(comparison.Endpoints(left, leftOwner, right, rightOwner))
}

func (r *Report) positions() map[position]*Node {
	nodes := make(map[position]*Node, len(r.Nodes))
	for i := range r.Nodes {
		if n := &r.Nodes[i]; n.Item != 0 {
			nodes[position{n.Type, n.Item}] = n
		}
	}
	return nodes
}

func (l claimList) addOwners(owners *adoption.Report, nodes map[position]*Node) {
	lineage := func(state int) string {
		if state < 1 || state > len(owners.LineageIDs) {
			return ""
		}
		return owners.LineageIDs[state-1]
	}
	for _, a := range owners.Aggregates {
		id, detail := lineage(a.State), ""
		if id != "" {
			detail = digest(a.Instances...)
		}
		l.add(a.Reason, nil, digest("state", id, a.Address), detail)
	}
	for _, f := range owners.Findings {
		n := nodes[position{f.Type, f.Item}]
		object := f.Identity()
		if n != nil {
			object = n.Key
		}
		for _, o := range f.Owners {
			id := lineage(o.State)
			lifecycle := ""
			if o.Deposed {
				lifecycle += "deposed"
			}
			if o.Tainted {
				lifecycle += "tainted"
			}
			subject := digest("owner", f.Type, object, id, o.Address, lifecycle)
			detail := id
			switch {
			case n == nil:
				reason := "state_only"
				if f.Status == "unsupported" {
					reason = "unsupported"
				}
				l.add(reason, nil, subject, detail)
				if f.Coverage != inventory.Complete {
					// The same subject says that a complete scan might explain
					// the claim. It cannot explain a second owner.
					if f.Status == "duplicate_owners" {
						subject = digest("coverage", subject)
					}
					l.add("insufficient_discovery", nil, subject, detail)
				}
			case lifecycle != "":
				l.add("manual_migration", n, subject, detail)
				fallthrough
			default:
				if slices.Contains(n.Reasons, "duplicate_ownership") {
					l.add("duplicate_ownership", n, subject, detail)
				}
			}
		}
	}
}

const managedBy = "managed-by"

// addManagers records what identified another owner, such as a stack or a
// controller. The review reports only that there is one.
func (l claimList) addManagers(snapshot inventory.Snapshot, nodes map[position]*Node) {
	for _, c := range snapshot.Collections {
		for i := range c.Resources {
			n := nodes[position{c.Type, i + 1}]
			if n == nil {
				continue
			}
			for _, reason := range n.Reasons {
				if reason != "external" && reason != "unknown_ownership" {
					continue
				}
				res := &c.Resources[i]
				parts := append([]string{res.Ownership, res.OwnerAccount}, res.Evidence...)
				for _, link := range res.Links {
					if link.Relation == managedBy {
						parts = append(parts, link.Type, link.Account, link.Region, link.ID)
					}
				}
				l.add(reason, n, digest("manager", n.Key), digest(parts...))
			}
		}
	}
}

// Trim drops the fields that only comparisons, ownership joins and graphs read.
// Call it once a snapshot has been through all of them: these fields take most
// of its memory, and a review needs only identities, ownership and managers.
func Trim(snapshots []inventory.Snapshot) {
	for _, s := range snapshots {
		for _, c := range s.Collections {
			for i := range c.Resources {
				r := &c.Resources[i]
				var managers []inventory.Link
				for _, link := range r.Links {
					if link.Relation == managedBy {
						managers = append(managers, link)
					}
				}
				r.Links, r.Config, r.Dependencies = managers, nil, nil
			}
		}
	}
}

func isDigest(s string) bool {
	return len(s) == 32 && strings.Trim(s, "0123456789abcdef") == ""
}

// consistent rejects comparison rows, decisions and claims that the resources
// and reasons of the same review do not support. An invented entry could make
// a new problem look like an old one.
func consistent(outer, side *Report, destination bool) bool {
	nodes := side.positions()
	carried := func(n *Node, reason string) bool {
		if n != nil {
			return slices.Contains(n.Reasons, reason)
		}
		return slices.Contains(side.Reasons, reason)
	}
	for _, c := range outer.Changes {
		item := c.Left
		if destination {
			item = c.Right
		}
		if item == 0 && (destination || c.Right != 0) {
			continue // describes the other side
		}
		n := nodes[position{c.Type, item}]
		if reason := c.Reason(destination); item != 0 && n == nil || reason != "" && !carried(n, reason) {
			return false
		}
	}
	numbers := make(map[int]*Node, len(nodes))
	for _, n := range nodes {
		numbers[n.Number] = n
	}
	for _, d := range outer.Decisions {
		n := numbers[d.Node]
		if (d.Side == "destination") == destination && (d.Node != 0 && n == nil || !carried(n, "policy_"+d.Status)) {
			return false
		}
	}
	o := side.Observation
	if o.Unresolved < 0 || o.Unresolved > 0 && !carried(nil, "unsupported") && !carried(nil, "state_out_of_scope") {
		return false
	}
	if o.ClaimsOmitted != 0 {
		return o.ClaimsOmitted > maxClaims && o.Claims == nil
	}
	if o.Claims == nil {
		return true
	}
	if len(o.Claims) > maxClaims {
		return false
	}
	seen := make(map[Claim]bool, len(o.Claims))
	count := make(map[Claim]int)
	for _, c := range o.Claims {
		n := numbers[c.Node]
		if c.Node != 0 && n == nil || !isDigest(c.Subject) || c.Detail != "" && !isDigest(c.Detail) || !carried(n, c.Reason) {
			return false
		}
		switch c.Reason {
		case "state_only", "unsupported", "state_out_of_scope":
			if n != nil {
				return false
			}
		case "insufficient_discovery":
		case "duplicate_ownership", "manual_migration", "external", "unknown_ownership",
			"configuration_drift", "unresolved_identity", "missing_destination", "unexpected_destination":
			if n == nil {
				return false
			}
		default:
			return false
		}
		key := Claim{Reason: c.Reason, Node: c.Node, Subject: c.Subject}
		if seen[key] {
			return false
		}
		seen[key] = true
		count[Claim{Reason: c.Reason, Node: c.Node}]++
		if c.Detail == "" {
			count[Claim{Reason: c.Reason, Node: c.Node}]++ // may merge several
		}
	}
	// These findings never exist without the claims that explain them.
	for _, reason := range []string{"state_only", "state_out_of_scope"} {
		if slices.Contains(side.Reasons, reason) && count[Claim{Reason: reason}] == 0 {
			return false
		}
	}
	for number, n := range numbers {
		if slices.Contains(n.Reasons, "duplicate_ownership") && count[Claim{Reason: "duplicate_ownership", Node: number}] < 2 {
			return false
		}
	}
	return true
}
