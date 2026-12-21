// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"slices"
	"strings"
)

// A typed filter selects only its own siblings within this service. Filters
// for another service can be present in the same import command.
func (s *GCPService) selects(kind string, siblings ...string) bool {
	selected := true
	for _, filter := range s.Filter {
		t := strings.TrimPrefix(filter.ServiceName, "google_")
		if t == kind {
			return true
		}
		if slices.Contains(siblings, t) {
			selected = false
		}
	}
	return selected
}

// Match FilterCleanup's AND across filters and OR within one value list.
// nil means unbounded; an empty intersection must not become a list call.
func (s *GCPService) values(kind, field string) []string {
	var values []string
	for _, filter := range s.Filter {
		if filter.FieldPath != field || filter.AcceptableValues == nil ||
			(filter.ServiceName != "" && strings.TrimPrefix(filter.ServiceName, "google_") != kind) {
			continue
		}
		if values == nil {
			values = make([]string, 0, len(filter.AcceptableValues))
			for _, value := range filter.AcceptableValues {
				if !slices.Contains(values, value) {
					values = append(values, value)
				}
			}
		} else {
			values = slices.DeleteFunc(values, func(v string) bool { return !slices.Contains(filter.AcceptableValues, v) })
		}
	}
	return values
}

func matchesValue(values []string, value string) bool {
	return values == nil || slices.Contains(values, value)
}

func resourceSegment(value string) bool {
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, `/\`)
}

// Strip only the current scope. A foreign ID must never trigger a GET in
// either project, or a fallback to scanning the whole collection.
func (s *GCPService) exactNames(kind, prefix, field string) []string {
	ids, names := s.values(kind, "id"), s.values(kind, field)
	if ids == nil {
		return slices.DeleteFunc(names, func(name string) bool { return !resourceSegment(name) })
	}
	out := ids[:0]
	for _, id := range ids {
		if name, ok := strings.CutPrefix(id, prefix); ok && resourceSegment(name) && matchesValue(names, name) {
			out = append(out, name)
		}
	}
	return out
}
