// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"cmp"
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

func (report *comparison) compareDependencies(f Finding, a, b inventory.Resource) {
	if f.Type == "aws_iam_role" && len(a.Dependencies)+len(b.Dependencies) > 0 {
		x, okX := principals(a.Dependencies, report.left.labels)
		y, okY := principals(b.Dependencies, report.right.labels)
		if !okX || !okY {
			report.add(f, "ambiguous", "trusted_principals", "invalid principal")
		} else if !maps.Equal(x, y) {
			report.add(f, "drift", "trusted_principals", "different relationships")
		}
		a.Dependencies, b.Dependencies = nil, nil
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
		add := func(link inventory.Link) {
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
		for _, link := range r.Links {
			add(link)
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
			add(link)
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
		report.add(f, "unknown", "dependencies", "missing reference or incomplete target coverage")
	}
	if inferred {
		report.add(f, "unknown", "dependencies", "inferred relationship")
	}
	if unresolved {
		report.add(f, "ambiguous", "dependencies", "unresolved dependency")
	}
	for link, e := range observed {
		if e.observed != 0 && e.observed|e.inferred|uncertain[link.relation] != both {
			report.add(f, "drift", "dependencies", "different relationships")
			break
		}
	}
}
