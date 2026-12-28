// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"cmp"
	"fmt"
	"maps"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// Raw relation names, IDs and account values never leave this index.
type relation struct{ name, target string }
type edge struct {
	relation
	endpoint identity
}

type resolvedTarget struct {
	endpoint   identity
	ownerKnown bool
}

type edgeEvidence struct {
	observed, inferred, scoped uint8
}

// Network readers can observe an exact ID without knowing who owns it.
// Other inferred links may be guesses about the relationship itself.
func inferredNetwork(link inventory.Link) bool {
	return link.Type == "aws_vpc" || link.Type == "aws_subnet" || link.Type == "aws_security_group"
}

// A mapped endpoint still needs an observation in the link's actual scope.
// In particular an explicit account must not be rewritten to a shared owner.
func (s side) resolve(link inventory.Link, same bool, opposite side) (resolvedTarget, bool) {
	i := s.positions[link.Type][link.ID]
	if i == 0 || strings.TrimSpace(link.Relation) == "" || strings.TrimSpace(link.ID) == "" {
		return resolvedTarget{}, false
	}
	r := s.collections[link.Type].Resources[i-1]
	if link.Account != "" && link.Account != cmp.Or(r.OwnerAccount, s.account) {
		return resolvedTarget{}, false
	}
	k := identity{link.Type, link.ID}
	if label := s.labels[k]; label != "" {
		return resolvedTarget{identity{"logical", label}, r.Ownership == "account" || r.OwnerAccount != ""}, true
	}
	return resolvedTarget{k, true}, same && r.Ownership == "account" && s.opposite[k] == "" && !opposite.external(link.Type, link.ID)
}

// Role trust links are graph projections of the literal ARNs, not extra
// prerequisites for comparing policies. Preserve paths in the literal check.
func trustLinks(principals []string) map[inventory.Link]bool {
	links := make(map[inventory.Link]bool, len(principals))
	for _, id := range principals {
		parts := strings.SplitN(id, ":", 6)
		if len(parts) != 6 || parts[0] != "arn" || parts[1] == "" || parts[2] != "iam" || parts[3] != "" || len(parts[4]) != 12 || strings.Trim(parts[4], "0123456789") != "" {
			continue
		}
		link := inventory.Link{Relation: "trust_principal", Account: parts[4], Region: "global"}
		switch {
		case strings.HasPrefix(parts[5], "role/"):
			link.Type, link.ID = "aws_iam_role", parts[5][strings.LastIndexByte(parts[5], '/')+1:]
		case strings.HasPrefix(parts[5], "oidc-provider/"):
			link.Type, link.ID = "aws_iam_openid_connect_provider", id
		default:
			continue
		}
		spec, _ := inventory.Lookup(link.Type)
		if spec.StateID.MatchString(link.ID) {
			links[link] = true
		}
	}
	return links
}

func (report *comparison) compareDependencies(f Finding, a, b inventory.Resource) {
	add := func(kind, field, reason string) {
		g := f
		if report.migration {
			g.detail = fmt.Sprintf("%#v", []any{a.Dependencies, a.Links, b.Dependencies, b.Links})
		}
		report.add(g, kind, field, reason)
	}
	if f.Type == "aws_iam_role" && len(a.Dependencies)+len(b.Dependencies) > 0 {
		x, okX := principals(a.Dependencies, b.Dependencies, report.left.labels)
		y, okY := principals(b.Dependencies, a.Dependencies, report.right.labels)
		if !okX || !okY {
			add("ambiguous", "trusted_principals", "invalid principal")
		} else if !maps.Equal(x, y) {
			add("drift", "trusted_principals", "different relationships")
		}
		if len(a.Links)+len(b.Links) == 0 {
			return
		}
	}
	requiresVPC := f.Type == "aws_subnet" || f.Type == "aws_security_group"
	if !requiresVPC && len(a.Links)+len(b.Links)+len(a.Dependencies)+len(b.Dependencies) == 0 {
		return
	}
	// A gap can explain a missing edge on its side, not an observed edge
	// on that side. Conflicting single-valued references invalidate both.
	const left, right = 1, 2
	const both = left | right
	observed := make(map[edge]edgeEvidence)
	uncertain := make(map[relation]uint8)
	var inferred, unresolved, incomplete bool
	collect := func(s, other side, r inventory.Resource, mask uint8) {
		vpcs, clusters := 0, 0
		addLink := func(link inventory.Link) {
			key := relation{link.Relation, link.Type}
			if requiresVPC && link.Type == "aws_vpc" && link.Relation == "vpc" {
				vpcs++
			}
			if f.Type == "aws_db_instance" && link.Type == "aws_rds_cluster" && link.Relation == "cluster" {
				clusters++
			}
			inScope := link.Type != "" && (link.Region == "" || link.Region == s.region)
			complete := s.collection(link.Type).Status == inventory.Complete && other.collection(link.Type).Status == inventory.Complete
			if inScope && complete && (!link.Inferred || inferredNetwork(link)) {
				if target, ok := s.resolve(link, report.same, other); ok {
					k := edge{key, target.endpoint}
					e := observed[k]
					if target.ownerKnown {
						e.scoped |= mask
					}
					if link.Inferred {
						e.inferred |= mask
					} else {
						e.observed |= mask
					}
					observed[k] = e
					return
				}
			}
			switch {
			case link.Inferred:
				inferred = true
			case inScope && !complete:
				incomplete = true
			default:
				unresolved = true
			}
			uncertain[key] |= mask
		}
		var trust map[inventory.Link]bool
		for _, link := range r.Links {
			if f.Type == "aws_iam_role" && link.Relation == "trust_principal" {
				if trust == nil {
					trust = trustLinks(r.Dependencies)
				}
				link.Account = cmp.Or(link.Account, s.account)
				link.Region = cmp.Or(link.Region, s.region)
				if !trust[link] {
					unresolved = true
				}
				continue
			}
			addLink(link)
		}
		if f.Type == "aws_iam_role" {
			return
		}
		// Only these legacy scalar relationships have an unambiguous type.
		for _, id := range r.Dependencies {
			link := inventory.Link{ID: id}
			switch {
			case requiresVPC:
				link.Type, link.Relation = "aws_vpc", "vpc"
			case f.Type == "aws_db_instance":
				link.Type, link.Relation = "aws_rds_cluster", "cluster"
			}
			addLink(link)
		}
		if requiresVPC && vpcs == 0 {
			incomplete = true
			uncertain[relation{"vpc", "aws_vpc"}] |= mask
		}
		if vpcs > 1 {
			unresolved = true
			uncertain[relation{"vpc", "aws_vpc"}] = both
		}
		if clusters > 1 {
			unresolved = true
			uncertain[relation{"cluster", "aws_rds_cluster"}] = both
		}
	}
	collect(report.left, report.right, a, left)
	collect(report.right, report.left, b, right)
	// A mapping names counterparts but cannot prove ownership. Only the
	// same resolved edge with a known owner on both sides confirms inference.
	for link, e := range observed {
		if e.inferred != 0 && e.scoped != both {
			inferred = true
			uncertain[link.relation] |= e.inferred
		}
	}
	if incomplete {
		add("unknown", "dependencies", "missing reference or incomplete target coverage")
	}
	if inferred {
		add("unknown", "dependencies", "inferred relationship")
	}
	if unresolved {
		add("ambiguous", "dependencies", "unresolved dependency")
	}
	for link, e := range observed {
		if e.observed != 0 && e.observed|e.inferred|uncertain[link.relation] != both {
			add("drift", "dependencies", "different relationships")
			break
		}
	}
}
