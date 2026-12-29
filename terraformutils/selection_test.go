// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// An account has zones with records and keys. Records have notes. The IDs of
// records and notes name their parents, those of keys do not.
type testObject struct {
	kind, id string
	parent   *testObject
	below    []*testObject
}

var testKinds = Kind{Name: "zone", Below: []Kind{
	{Name: "record", Under: IDsStartWithParent("/"), Below: []Kind{{Name: "note", Under: IDsStartWithParent("/")}}},
	{Name: "key"},
}}

func underTestPath(id string, path []string) bool {
	return strings.HasPrefix(id, path[len(path)-1]+"/")
}

// imported is the documented rule, for an object whose parents are known.
func imported(filters []ResourceFilter, o *testObject) bool {
	matches := func(kind, id string) bool {
		for _, f := range filters {
			if f.ServiceName == kind && f.FieldPath == "id" && !slices.Contains(f.AcceptableValues, id) {
				return false
			}
		}
		return true
	}
	if !matches("", o.id) {
		return false
	}
	for ; o != nil; o = o.parent {
		if slices.ContainsFunc(filters, func(f ResourceFilter) bool { return f.ServiceName == o.kind }) {
			return matches(o.kind, o.id)
		}
	}
	return true
}

// discovery reads the lists of an account as a generator does.
type discovery struct {
	filters []ResourceFilter
	found   []string
	reads   map[string]bool // lists, by kind and parent
}

func (d *discovery) list(s Selection, objects []*testObject, parent *testObject) {
	if !s.Reads() {
		return
	}
	d.reads[s.kind.Name+" below "+parentID(parent)] = true
	for _, o := range objects {
		if o.kind != s.kind.Name {
			continue
		}
		if s.Emits(o.id) {
			d.found = append(d.found, o.id)
		}
		below := false
		for _, kind := range s.kind.Below {
			next := s.Below(kind.Name, o.id)
			below = below || next.Reads()
			d.list(next, o.below, o)
		}
		if below != s.Visits(o.id) {
			d.found = append(d.found, "Visits differs for "+o.id)
		}
	}
}

func parentID(o *testObject) string {
	if o == nil {
		return "the account"
	}
	return o.id
}

// couldMatter looks for any object that a list could have, also one that does
// not exist, for which the rule says yes.
func couldMatter(filters []ResourceFilter, kind Kind, parent *testObject) bool {
	ids := []string{parentID(parent) + "/new"}
	known, _, _ := strings.Cut(parentID(parent), "/new") // the real part of the path
	for _, f := range filters {
		if f.FieldPath != "id" {
			continue
		}
		for _, id := range f.AcceptableValues {
			if kind.Name != "key" && known != parentID(nil) && !strings.HasPrefix(id, known+"/") {
				continue
			}
			ids = append(ids, id)
			// It can also be below an object of this list.
			for i := range id {
				if id[i] == '/' {
					ids = append(ids, id[:i])
				}
			}
		}
	}
	for _, id := range ids {
		o := &testObject{kind: kind.Name, id: id, parent: parent}
		if imported(filters, o) || slices.ContainsFunc(kind.Below, func(child Kind) bool { return couldMatter(filters, child, o) }) {
			return true
		}
	}
	return false
}

// For any account and any filters, discovery finds what the rule says, and
// reads only lists that could have something to import.
func TestSelectionFollowsTheRule(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a repeatable test
	sizes := map[int]int{}
	for range 20000 {
		var zones, all []*testObject
		add := func(parent *testObject, kind, id string) *testObject {
			o := &testObject{kind: kind, id: id, parent: parent}
			if all = append(all, o); parent == nil {
				zones = append(zones, o)
			} else {
				parent.below = append(parent.below, o)
			}
			return o
		}
		for z := range random.IntN(4) {
			zone := add(nil, "zone", fmt.Sprintf("z%d", z))
			for r := range random.IntN(3) {
				record := add(zone, "record", fmt.Sprintf("%s/r%d", zone.id, r))
				for n := range random.IntN(3) {
					add(record, "note", fmt.Sprintf("%s/n%d", record.id, n))
				}
			}
			for k := range random.IntN(2) {
				add(zone, "key", fmt.Sprintf("k%d%d", z, k))
			}
		}
		ids := []string{"z0", "z1", "z2", "z9", "z0/r0", "z1/r0", "z1/r1", "z9/r0", "z0/r0/n0", "z1/r1/n0", "k00", "k10", "k99"}
		s := &Service{}
		for range random.IntN(5) {
			filter := ResourceFilter{ServiceName: []string{"", "zone", "record", "note", "key", "other"}[random.IntN(6)], FieldPath: "id"}
			if random.IntN(4) == 0 {
				filter.FieldPath = "name"
			}
			for range 1 + random.IntN(4) {
				filter.AcceptableValues = append(filter.AcceptableValues, ids[random.IntN(len(ids))])
			}
			s.Filter = append(s.Filter, filter)
		}

		var want []string
		for _, o := range all {
			if imported(s.Filter, o) {
				want = append(want, o.id)
			}
		}
		top := s.Selection(testKinds)
		asked := zones
		if only, everything := top.IDs(); !everything {
			asked = slices.DeleteFunc(slices.Clone(zones), func(o *testObject) bool { return !slices.Contains(only, o.id) })
			if (len(only) != 0) != top.Reads() {
				t.Fatalf("%v: the list needs %v, but Reads() = %t", s.Filter, only, top.Reads())
			}
		}
		d := &discovery{filters: s.Filter, reads: map[string]bool{}}
		d.list(top, asked, nil)
		slices.Sort(want)
		slices.Sort(d.found)
		if !slices.Equal(d.found, want) {
			t.Fatalf("%v: found %v, want %v", s.Filter, d.found, want)
		}
		sizes[min(len(want), 2)]++

		check := func(kind Kind, parent *testObject) {
			if name := kind.Name + " below " + parentID(parent); d.reads[name] && !couldMatter(s.Filter, kind, parent) {
				t.Fatalf("%v: a needless read of %s", s.Filter, name)
			}
		}
		check(testKinds, nil)
		for _, o := range all {
			switch o.kind {
			case "zone":
				check(testKinds.Below[0], o)
				check(testKinds.Below[1], o)
			case "record":
				check(testKinds.Below[0].Below[0], o)
			}
		}
	}
	if sizes[0] < 1000 || sizes[1] < 1000 || sizes[2] < 1000 {
		t.Errorf("the filters are too alike: %v", sizes)
	}
}

func TestSelectionIDs(t *testing.T) {
	leaf := Kind{Name: "zone"}
	for _, tc := range []struct {
		kind    Kind
		filters []string
		want    string
	}{
		{testKinds, nil, "all"},
		{testKinds, []string{"zone=a:b"}, "[a b]"},
		{testKinds, []string{"sample_zone=a:b", "zone=b:c"}, "[b]"},
		{testKinds, []string{"zone=a", "zone=b"}, "[]"}, // nothing, not everything
		{testKinds, []string{"zone=a", "Type=zone;Name=name;Value=x"}, "[a]"},
		{testKinds, []string{"Type=zone;Name=name;Value=x"}, "all"},
		{testKinds, []string{"zone=a", "other=x"}, "[a]"},
		{testKinds, []string{"zone=a", "note=b/r/n"}, "all"},
		{testKinds, []string{"zone=a", "Type=key;Name=name;Value=x"}, "all"},
		{testKinds, []string{"zone=a", "Name=id;Value=a"}, "all"}, // a record can have this ID, too
		{leaf, []string{"zone=a:b", "Name=id;Value=b:c"}, "[b]"},
		{leaf, []string{"Name=id;Value=a"}, "all"}, // not known to be the ID of a zone
	} {
		s := &Service{ProviderName: "sample"}
		if err := s.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		ids, all := s.Selection(tc.kind).IDs()
		got := fmt.Sprint(ids)
		if all {
			got = "all"
		}
		if got != tc.want {
			t.Errorf("%v: got %s, want %s", tc.filters, got, tc.want)
		}
	}
}
