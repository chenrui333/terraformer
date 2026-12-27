// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// A FilterCheck finds out which filters of the user matched something in one
// service. Generators apply filters in many places and forms, so it compares
// the filters with the discovered resources instead.
type FilterCheck struct {
	raw, before []ResourceFilter
	after       []ResourceFilter // discovery can use other names for types
	requests    []importreport.Request
	// One entry for each request: the filter and its value.
	filter, value []int
	types         map[string]bool
}

// NewFilterCheck starts before discovery, which can rewrite filter values. It
// returns nil if there are no filters.
func NewFilterCheck(raw []string, service ServiceGenerator) *FilterCheck {
	if len(raw) == 0 {
		return nil
	}
	c := &FilterCheck{}
	for _, f := range service.GetFilters() {
		f.AcceptableValues = slices.Clone(f.AcceptableValues)
		c.before = append(c.before, f)
	}
	var err error
	if c.raw, err = ParseFilters(raw); err != nil {
		c.raw = c.before // the service has its own syntax
	}
	for i, f := range c.before {
		if f.FieldPath != "id" {
			continue
		}
		// Filters that exclude all of each other's IDs are a mistake to report.
		selects := slices.ContainsFunc(f.AcceptableValues, func(id string) bool { return !c.excluded(i, id) })
		for j, id := range f.AcceptableValues {
			key, ok := c.key(i, j)
			if !ok || selects && c.excluded(i, id) {
				continue
			}
			c.requests = append(c.requests, importreport.Request{Key: key, Type: f.ServiceName, ID: id})
			c.filter, c.value = append(c.filter, i), append(c.value, j)
		}
	}
	return c
}

// excluded reports whether another ID filter for the same type leaves this ID
// out. Terraformer applies all of them, so the user does not ask for it.
func (c *FilterCheck) excluded(i int, id string) bool {
	return slices.ContainsFunc(c.before, func(f ResourceFilter) bool {
		return f.FieldPath == "id" && f.AcceptableValues != nil && f.IsApplicable(c.before[i].ServiceName) &&
			!slices.ContainsFunc(f.AcceptableValues, func(other string) bool { return sameObject(id, other) })
	})
}

// key identifies a value or, for j < 0, a whole filter in every service.
func (c *FilterCheck) key(i, j int) (string, bool) {
	f := c.before[i]
	if len(c.raw) <= len(c.before) && i < len(c.raw) {
		f = c.raw[i]
	} else {
		// The service dropped the filters of other services, or added some for
		// the same value under another type.
		same := func(raw ResourceFilter) bool {
			return raw.FieldPath == f.FieldPath && slices.Equal(raw.AcceptableValues, f.AcceptableValues)
		}
		n := slices.IndexFunc(c.raw, func(raw ResourceFilter) bool {
			return same(raw) && (raw.ServiceName == f.ServiceName || strings.HasSuffix(raw.ServiceName, "_"+f.ServiceName))
		})
		if n < 0 && len(c.raw) < len(c.before) {
			n = slices.IndexFunc(c.raw, same)
			if n < 0 {
				return "", false
			}
		}
		if n >= 0 {
			f = c.raw[n]
		}
	}
	key := f.ServiceName + "\x00" + f.FieldPath + "\x00"
	if j < 0 {
		return key + strings.Join(f.AcceptableValues, "\x00"), true
	}
	if j >= len(f.AcceptableValues) {
		return "", false
	}
	return key + f.AcceptableValues[j], true
}

// importIDs returns the IDs that an ID filter can name.
func importIDs(r *Resource) []string {
	ids := []string{r.InstanceState.ID}
	if id, _ := r.InstanceState.Meta["import_id"].(string); id != "" {
		ids = append(ids, id)
	}
	return ids
}

// Discovered compares ID filters with everything that discovery returned. Call
// it before the service drops what the filters exclude.
func (c *FilterCheck) Discovered(service ServiceGenerator, skips *importreport.Skips) {
	if c == nil || len(c.requests) == 0 {
		return
	}
	after := service.GetFilters()
	c.after = slices.Clone(after)
	c.types = make(map[string]bool)
	index := make(map[string][]int, len(c.requests))
	for n := range c.requests {
		i, j := c.filter[n], c.value[n]
		id := c.before[i].AcceptableValues[j]
		c.requests[n].Found = c.requests[n].Found || skips.Named(id)
		index[id] = append(index[id], n)
		if i >= len(after) || after[i].FieldPath != "id" {
			continue
		}
		values := after[i].AcceptableValues
		switch {
		case len(values) >= len(c.before[i].AcceptableValues):
			if values[j] != id {
				index[values[j]] = append(index[values[j]], n)
			}
		default: // merged, so any of them can stand for this one
			for _, value := range values {
				index[value] = append(index[value], n)
			}
		}
	}
	rows := service.GetResources()
	for i := range rows {
		r := &rows[i]
		if r.InstanceState == nil || r.InstanceInfo == nil {
			continue
		}
		c.types[r.ServiceName()] = true
		for _, id := range importIDs(r) {
			for _, n := range index[id] {
				if c.applies(c.filter[n], r) {
					c.requests[n].Found = true
				}
			}
		}
	}
}

// Kept compares the remaining ID filters with the resources that survived
// them. Some generators accept other forms of an ID.
func (c *FilterCheck) Kept(service ServiceGenerator) {
	if c == nil {
		return
	}
	rows := service.GetResources()
	for n := range c.requests {
		request := &c.requests[n]
		if request.Found {
			continue
		}
		for i := range rows {
			r := &rows[i]
			if r.InstanceState == nil || r.InstanceInfo == nil {
				continue
			}
			ids := importIDs(r)
			if c.applies(c.filter[n], r) {
				if slices.ContainsFunc(ids, func(id string) bool { return sameObject(id, request.ID) }) {
					request.Found = true
					break
				}
			} else if !request.Parent {
				// A generator can use the ID to find children of an object that
				// it does not return itself.
				request.Parent = slices.ContainsFunc(ids, func(id string) bool { return childOf(id, request.ID) })
				for _, value := range r.InstanceState.Attributes {
					request.Parent = request.Parent || value == request.ID
				}
			}
		}
	}
}

// applies reports whether a filter selects resources of this type, by the name
// that the user or the service gave it.
func (c *FilterCheck) applies(i int, r *Resource) bool {
	typ := r.ServiceName()
	return c.before[i].IsApplicable(typ) || i < len(c.after) && c.after[i].FieldPath == "id" && c.after[i].IsApplicable(typ)
}

func sameObject(id, want string) bool {
	return strings.EqualFold(id, want) || endsWith(id, want) || endsWith(want, id)
}

// endsWith reports whether a long ID ends with a short one.
func endsWith(long, short string) bool {
	rest, ok := strings.CutSuffix(long, short)
	return ok && short != "" && rest != "" && separator(rest[len(rest)-1])
}

func childOf(id, parent string) bool {
	rest, ok := strings.CutPrefix(id, parent)
	return ok && parent != "" && rest != "" && separator(rest[0])
}

func separator(b byte) bool {
	return b != '-' && b != '_' && (b < '0' || b > '9') && (b < 'A' || b > 'Z') && (b < 'a' || b > 'z')
}

// Requests returns the result for ID filters.
func (c *FilterCheck) Requests() []importreport.Request {
	if c == nil {
		return nil
	}
	return c.requests
}

// Types returns the short types that discovery returned before any filter.
func (c *FilterCheck) Types() map[string]bool {
	if c == nil {
		return nil
	}
	return c.types
}

// Attributes returns whether each filter on another field matched a refreshed
// resource. Call it before the service drops what the filters exclude.
func (c *FilterCheck) Attributes(service ServiceGenerator) map[string]bool {
	if c == nil {
		return nil
	}
	matched := map[string]bool{}
	filters, rows := service.GetFilters(), service.GetResources()
	for i := range c.before {
		f := &c.before[i]
		key, ok := c.key(i, -1)
		if f.FieldPath == "id" || !ok {
			continue
		}
		if i < len(filters) && filters[i].FieldPath == f.FieldPath {
			f = &filters[i]
		}
		matched[key] = matched[key] || slices.ContainsFunc(rows, func(r Resource) bool {
			return r.InstanceState != nil && f.IsApplicable(r.ServiceName()) && f.Filter(r)
		})
	}
	return matched
}
