// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"slices"
	"strings"
)

// Kind is a type that discovery finds in one list, with the types that it can
// find only below an object of that list. Names have no provider prefix.
type Kind struct {
	Name string
	// Under reports whether an object with this ID can be below the objects of
	// the path, outermost first. An object that is not known yet has no name or
	// is left out at the end. Without Under, an ID can be below any object.
	Under func(id string, path []string) bool
	Below []Kind
}

// IDsStartWithParent is for IDs that repeat the whole ID of the parent, then a
// separator and a name.
func IDsStartWithParent(separator string) func(id string, path []string) bool {
	return func(id string, path []string) bool { return strings.HasPrefix(id, path[len(path)-1]+separator) }
}

// Selection says what the ID filters mean for one list, before anything is
// refreshed. Two questions have different answers: whether the list matters at
// all (Reads), and whether an object of it is imported (Emits).
//
//   - An ID filter without a type applies to every type.
//   - A type with a filter of its own is selected by it, wherever its objects
//     are. Another field than the ID has no answer yet, so it selects all.
//   - A type without one is imported below the parents that their filters
//     select. The filter on another field of a parent says nothing about it.
//
// Repeated filters intersect. The cleanups apply the same filters again.
type Selection struct {
	filters []ResourceFilter
	kind    Kind
	path    []string
	open    bool // no parent leaves out its children
}

// Selection starts at a list that has no parent.
func (s *Service) Selection(kind Kind) Selection {
	return Selection{filters: s.Filter, kind: kind, open: true}
}

// Emit adds a resource if the selection has it.
func (s *Service) Emit(from Selection, resource Resource) {
	if from.Emits(resource.InstanceState.ID) {
		s.Resources = append(s.Resources, resource)
	}
}

// IDs returns the only IDs that matter, or all = true if the whole list does.
// They can be none: then there is nothing to ask for.
func (s Selection) IDs() (ids []string, all bool) {
	if !s.limits(s.kind.Name) || s.childSelects(s.kind) || len(s.kind.Below) != 0 && s.limits("") {
		return nil, true
	}
	return s.intersect(s.kind.Name, true), false
}

// Reads reports whether an object of the list, or one below it, can be imported.
func (s Selection) Reads() bool { return s.reads(s.kind, s.open, s.path, [][]string{s.path}) }

// Emits reports whether an object is imported. Filters must use the same ID, so
// replace other names in them first.
func (s Selection) Emits(id string) bool { return s.allows(id) && s.matches("", id) }

// Below continues with a list below one object.
func (s Selection) Below(child, id string) Selection {
	next := Selection{filters: s.filters, kind: Kind{Name: child}, path: append(slices.Clone(s.path), id), open: s.allows(id)}
	if i := slices.IndexFunc(s.kind.Below, func(kind Kind) bool { return kind.Name == child }); i >= 0 {
		next.kind = s.kind.Below[i]
	}
	return next
}

// Visits reports whether anything below an object can be imported.
func (s Selection) Visits(id string) bool {
	return slices.ContainsFunc(s.kind.Below, func(kind Kind) bool { return s.Below(kind.Name, id).Reads() })
}

// allows decides without the filters that have no type.
func (s Selection) allows(id string) bool {
	if s.selects(s.kind.Name) {
		return s.matches(s.kind.Name, id)
	}
	return s.open
}

// reads looks at one list and those below it. The path has the known parents.
// Objects without a filter of their own can only be below one of the scopes.
func (s Selection) reads(kind Kind, open bool, path []string, scopes [][]string) bool {
	selected := s.selects(kind.Name)
	if selected {
		open, scopes = true, [][]string{path}
	}
	if open && (!s.limits(kind.Name) && !s.limits("") || len(kind.under(s.intersect(kind.Name, true), scopes)) != 0) {
		return true
	}
	if selected && s.limits(kind.Name) {
		ids := kind.under(s.intersect(kind.Name, false), scopes)
		open, scopes = len(ids) != 0, nil
		for _, id := range ids {
			scopes = append(scopes, append(slices.Clone(path), id))
		}
	} else {
		scopes = slices.Clone(scopes)
		for i, scope := range scopes {
			scopes[i] = append(slices.Clone(scope), "")
		}
	}
	path = append(slices.Clone(path), "")
	return slices.ContainsFunc(kind.Below, func(child Kind) bool { return s.reads(child, open, path, scopes) })
}

// under returns the IDs that can be below one of the paths.
func (k Kind) under(ids []string, paths [][]string) []string {
	return slices.DeleteFunc(ids, func(id string) bool {
		return !slices.ContainsFunc(paths, func(path []string) bool {
			for len(path) != 0 && path[len(path)-1] == "" {
				path = path[:len(path)-1]
			}
			return len(path) == 0 || k.Under == nil || k.Under(id, path)
		})
	})
}

// childSelects reports whether a type below this one has a filter of its own.
func (s Selection) childSelects(kind Kind) bool {
	return slices.ContainsFunc(kind.Below, func(child Kind) bool { return s.selects(child.Name) || s.childSelects(child) })
}

func (s Selection) selects(name string) bool {
	return slices.ContainsFunc(s.filters, func(filter ResourceFilter) bool { return filter.ServiceName == name })
}

// limits reports an ID filter. An empty name stands for filters without a type.
func (s Selection) limits(name string) bool {
	return slices.ContainsFunc(s.filters, func(filter ResourceFilter) bool { return filter.limitsID(name) })
}

func (s Selection) matches(name, id string) bool {
	return !slices.ContainsFunc(s.filters, func(filter ResourceFilter) bool {
		return filter.limitsID(name) && !slices.Contains(filter.AcceptableValues, id)
	})
}

// intersect returns the values that all ID filters of a type have in common,
// also with those for every type.
func (s Selection) intersect(name string, global bool) []string {
	var ids []string
	first := true
	for _, filter := range s.filters {
		if !filter.limitsID(name) && (!global || !filter.limitsID("")) {
			continue
		}
		if first {
			ids, first = slices.Clone(filter.AcceptableValues), false
			continue
		}
		ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(filter.AcceptableValues, id) })
	}
	return ids
}

func (rf ResourceFilter) limitsID(name string) bool {
	return rf.FieldPath == "id" && rf.AcceptableValues != nil && rf.ServiceName == name
}
