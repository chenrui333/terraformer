// SPDX-License-Identifier: Apache-2.0

package github

import (
	"slices"
	"strings"
)

// Keys are selected Terraform types. nil means unrestricted; an empty slice
// is a disjoint ID intersection. Post-refresh attribute filters still apply.
type inventorySelection map[string][]string

func (g *GithubService) selectInventory(types ...string) inventorySelection {
	selected := make(inventorySelection, len(types))
	global := false
	for i := range g.Filter {
		f := &g.Filter[i]
		if f.ServiceName == "" {
			global = true
			continue
		}
		name := strings.TrimPrefix(f.ServiceName, "github_")
		if !slices.Contains(types, name) {
			continue
		}
		f.ServiceName = name
		ids := selected[name]
		if f.FieldPath == "id" {
			if ids == nil {
				ids = append([]string{}, f.AcceptableValues...)
			} else {
				ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(f.AcceptableValues, id) })
			}
		}
		selected[name] = ids
	}
	// Global filters can also match unmentioned siblings. Keep those loaders
	// available for cleanup without widening the typed ID intersections.
	if global || len(selected) == 0 {
		for _, name := range types {
			if _, ok := selected[name]; !ok {
				selected[name] = nil
			}
		}
	}
	return selected
}

func (s inventorySelection) includes(name, id string) bool {
	ids, ok := s[name]
	return ok && (ids == nil || slices.Contains(ids, id))
}

// A webhook ID is numeric and does not identify its repository. Rule filters
// can use the GraphQL node ID instead of the repository:pattern import ID.
func childParent(name, id string) string {
	if name == "repository_webhook" {
		return ""
	}
	parent, _, ok := strings.Cut(id, ":")
	if !ok {
		return ""
	}
	return parent
}

func (s inventorySelection) needsParent(name, parent string) bool {
	ids, ok := s[name]
	if !ok || ids == nil {
		return ok
	}
	for _, id := range ids {
		if p := childParent(name, id); p == "" || p == parent {
			return true
		}
	}
	return false
}

func (s inventorySelection) parents(parentType string) []string {
	parents := []string{}
	seen := make(map[string]bool)
	for name, ids := range s {
		if ids == nil {
			return nil
		}
		for _, id := range ids {
			if name != parentType {
				id = childParent(name, id)
				if id == "" {
					return nil
				}
			}
			if !seen[id] {
				parents = append(parents, id)
				seen[id] = true
			}
		}
	}
	slices.Sort(parents)
	return parents
}
