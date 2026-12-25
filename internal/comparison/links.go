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

// A mapped endpoint still needs an observation in the link's actual scope.
// In particular an explicit account must not be rewritten to a shared owner.
func (s side) resolve(link inventory.Link, same bool, opposite side) (identity, bool) {
	i := s.positions[link.Type][link.ID]
	if i == 0 || strings.TrimSpace(link.Relation) == "" || strings.TrimSpace(link.ID) == "" {
		return identity{}, false
	}
	r := s.collections[link.Type].Resources[i-1]
	if link.Account != "" && link.Account != cmp.Or(r.OwnerAccount, s.account) {
		return identity{}, false
	}
	k := identity{link.Type, link.ID}
	if label := s.labels[k]; label != "" {
		return identity{"logical", label}, true
	}
	return k, same && r.Ownership == "account" && s.opposite[k] == "" && !opposite.external(link.Type, link.ID)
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
	// Compare sets, not slice positions. A gap only withholds drift for its
	// own relationship, never an unrelated observed change on the same row.
	observed := make(map[edge]uint8)
	uncertain := make(map[relation]bool)
	var inferred, unresolved, incomplete, untyped bool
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
			switch {
			case link.Inferred:
				inferred = true
			case link.Type == "":
				untyped, unresolved = true, true
			case link.Region != "" && link.Region != s.region:
				unresolved = true
			case s.collection(link.Type).Status != inventory.Complete || other.collection(link.Type).Status != inventory.Complete:
				incomplete = true
			default:
				if target, ok := s.resolve(link, report.same, other); ok {
					observed[edge{key, target}] |= mask
					return
				}
				unresolved = true
			}
			uncertain[key] = true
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
			uncertain[relation{"vpc", "aws_vpc"}] = true
		}
		if vpcs > 1 {
			unresolved = true
			uncertain[relation{"vpc", "aws_vpc"}] = true
		}
		if clusters > 1 {
			unresolved = true
			uncertain[relation{"cluster", "aws_rds_cluster"}] = true
		}
	}
	collect(report.left, report.right, a, 1)
	collect(report.right, report.left, b, 2)
	if incomplete {
		report.add(f, "unknown", "dependencies", "missing reference or incomplete target coverage")
	}
	if inferred {
		report.add(f, "unknown", "dependencies", "inferred relationship")
	}
	if unresolved {
		report.add(f, "ambiguous", "dependencies", "unresolved dependency")
	}
	if untyped {
		return
	}
	for link, mask := range observed {
		if mask != 3 && !uncertain[link.relation] {
			report.add(f, "drift", "dependencies", "different relationships")
			break
		}
	}
}
