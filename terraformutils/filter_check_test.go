// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Service names say nothing about the types that a service returns. Children
// that refer to a requested object do not show that it was read.
func TestChildrenDoNotAnswerForARequestedParent(t *testing.T) {
	for _, service := range []string{"disk", "sample_disk", "storage", "snapshots"} {
		s := &Service{ProviderName: "sample", Resources: []Resource{
			NewResource("canary/1", "one", "sample_snapshot", "sample", map[string]string{"disk_id": "canary"}, nil, nil),
		}}
		filters := []string{"disk=canary"}
		if err := s.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		report := importreport.New()
		report.BeginScope("sample", 1, importreport.Output{})
		skips := report.RecognizeService(service)
		check := NewFilterCheck(filters, s)
		check.Discovered(s, skips)
		s.InitialCleanup()
		check.Kept(s)
		requests := check.Requests()
		requests[0].FullType = "sample_disk"
		report.Requested(service, requests, check.Types())
		report.ServiceDiscovered(service, 1, len(s.Resources))
		o := report.Outcome(importreport.Options{Strict: true})
		if o.Complete || !o.Blocked() || o.NotFound != 1 {
			t.Errorf("%s: complete %v, %d missing IDs", service, o.Complete, o.NotFound)
		}
	}
}

// The check finds an object by its import ID, so the cleanup must keep it.
func TestImportIDSelectsAnObject(t *testing.T) {
	child := func(parent string) Resource {
		r := NewSimpleResource("shared", parent, "sample_disk", "sample", nil)
		r.InstanceState.Meta = map[string]any{"import_id": parent + "/shared"}
		return r
	}
	for filter, want := range map[string]int{"disk=one/shared": 1, "disk=shared": 2, "disk=three/shared": 0} {
		s := &Service{ProviderName: "sample", Resources: []Resource{child("one"), child("two")}}
		if err := s.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		check := NewFilterCheck([]string{filter}, s)
		check.Discovered(s, &importreport.Skips{})
		s.InitialCleanup()
		check.Kept(s)
		if found := check.Requests()[0].Found; len(s.Resources) != want || found != (want != 0) {
			t.Errorf("%s: kept %d objects, found %v; want %d", filter, len(s.Resources), found, want)
		}
	}
}

func TestFilterCheck(t *testing.T) {
	object := func(typ, id string, attributes map[string]string) Resource {
		return NewResource(id, id, "sample_"+typ, "sample", attributes, nil, nil)
	}
	for _, tc := range []struct {
		name    string
		filters []string
		found   []Resource
		rewrite func(*Service)
		want    []string // IDs that something matched
	}{
		{name: "typed", filters: []string{"disk=a:b"}, found: []Resource{object("disk", "a", nil), object("disk", "c", nil)}, want: []string{"a"}},
		// A service that does not know the full type imports every disk.
		{name: "full type", filters: []string{"sample_disk=a"}, found: []Resource{object("disk", "a", nil)}},
		{name: "other type", filters: []string{"disk=a"}, found: []Resource{object("pool", "a", nil)}},
		{name: "global", filters: []string{"Name=id;Value=a:b"}, found: []Resource{object("pool", "b", nil)}, want: []string{"b"}},
		{name: "case", filters: []string{"disk=/Groups/A"}, found: []Resource{object("disk", "/groups/a", nil)}, rewrite: func(s *Service) {
			s.Filter[0].AcceptableValues[0] = "/groups/a"
		}, want: []string{"/Groups/A"}},
		{name: "rewritten", filters: []string{"disk='team:one':'team:two'"}, found: []Resource{object("disk", "2", nil)}, rewrite: func(s *Service) {
			s.Filter[0].AcceptableValues = []string{"1", "2"}
		}, want: []string{"team:two"}},
		{name: "merged", filters: []string{"disk=x:y"}, found: []Resource{object("disk", "only", nil)}, rewrite: func(s *Service) {
			s.Filter[0].AcceptableValues = []string{"only"}
		}, want: []string{"x", "y"}},
		{name: "short and full", filters: []string{"disk=zone/a:b"}, found: []Resource{object("disk", "a", nil), object("disk", "zone/b", nil)}, rewrite: func(s *Service) {
			s.Filter[0].AcceptableValues = []string{"zone/a", "b", "a", "zone/b"}
		}, want: []string{"zone/a", "b"}},
		{name: "renamed type", filters: []string{"key_store=a:b"}, found: []Resource{object("mount", "a", nil)}, rewrite: func(s *Service) {
			s.Filter[0].ServiceName = "mount"
		}, want: []string{"a"}},
		{name: "similar IDs", filters: []string{"disk=example.com:www.example.com"}, found: []Resource{object("disk", "www.example.com", nil)}, want: []string{"www.example.com"}},
		{name: "ID with a path", filters: []string{"disk=app:team/app"}, found: []Resource{object("disk", "team/app", nil)}, want: []string{"team/app"}},
		{name: "IDs that differ in case", filters: []string{"disk=abC:abc"}, found: []Resource{object("disk", "abc", nil)}, want: []string{"abc"}},
		{name: "one object for two IDs", filters: []string{"disk=a/web:b/web"}, found: []Resource{object("disk", "web", nil)}, rewrite: func(s *Service) {
			s.Filter[0].AcceptableValues = append(s.Filter[0].AcceptableValues, "web")
		}, want: []string{"a/web"}},
		{name: "similar name", filters: []string{"disk=app"}, found: []Resource{object("disk", "my-app", nil)}, rewrite: func(s *Service) {
			s.Filter[0].AcceptableValues = append(s.Filter[0].AcceptableValues, "my-app")
		}},
		{name: "parent", filters: []string{"pool=p:q:r"}, found: []Resource{object("disk", "p/a", nil), object("disk", "b", map[string]string{"pool": "q"}), object("disk", "rs", nil)}},
	} {
		s := &Service{ProviderName: "sample"}
		if err := s.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		check := NewFilterCheck(tc.filters, s)
		s.Resources = tc.found
		if tc.rewrite != nil {
			tc.rewrite(s)
		}
		check.Discovered(s, nil)
		s.InitialCleanup()
		check.Kept(s)
		var found []string
		for _, request := range check.Requests() {
			if request.Found {
				found = append(found, request.ID)
			}
		}
		if !slices.Equal(found, tc.want) {
			t.Errorf("%s: found %v, want %v", tc.name, found, tc.want)
		}
	}

	// A skipped object exists. Filters on other fields only count.
	s, skips := &Service{ProviderName: "sample"}, &importreport.Skips{}
	filters := []string{"disk=a", "Type=disk;Name=size;Value=1", "Type=disk;Name=size;Value=2", "Name=color"}
	if err := s.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	s.CollectSkips(skips)
	check := NewFilterCheck(filters, s)
	s.CountSkipped(importreport.ReasonDeleted, "sample_disk", "a")
	check.Discovered(s, skips)
	if !check.Requests()[0].Found {
		t.Error("a skipped object is not missing")
	}
	s.Resources = []Resource{object("disk", "a", map[string]string{"size": "2"})}
	matched := 0
	for _, ok := range check.Attributes(s) {
		if ok {
			matched++
		}
	}
	if len(check.Attributes(s)) != 3 || matched != 1 {
		t.Errorf("attribute filters: %v", check.Attributes(s))
	}
	if NewFilterCheck(nil, s) != nil {
		t.Error("checks filters that nobody gave")
	}
}

// Terraformer applies all filters for a type, so an ID in only one of them is
// excluded, not missing.
func TestFilterCheckCombinesFilters(t *testing.T) {
	for _, tc := range []struct {
		filters, want []string
	}{
		{[]string{"disk=a:b", "disk=a"}, []string{"a", "a"}},
		{[]string{"disk=a:b", "Name=id;Value=a:p", "pool=p"}, []string{"a", "a", "p", "p"}},
		{[]string{"disk=a", "pool=p"}, []string{"a", "p"}},
		{[]string{"disk=a", "disk=b"}, []string{"a", "b"}},             // they select nothing
		{[]string{"disk='zone/a'", "disk=a"}, []string{"zone/a", "a"}}, // the same object
	} {
		s := &Service{ProviderName: "sample"}
		if err := s.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, request := range NewFilterCheck(tc.filters, s).Requests() {
			ids = append(ids, request.ID)
		}
		if !slices.Equal(ids, tc.want) {
			t.Errorf("%v asks for %v, want %v", tc.filters, ids, tc.want)
		}
	}
}

// Some services keep only their own filters, and others keep all of them. Both
// must agree on which request they found.
func TestFilterCheckNamesRequestsAlike(t *testing.T) {
	filters := []string{"sample_pool=a", "sample_disk=a", "Type=pool;Name=size;Value=1"}
	all, own := &Service{ProviderName: "sample"}, &Service{ProviderName: "sample"}
	if err := all.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	own.Filter = []ResourceFilter{{ServiceName: "disk", FieldPath: "id", AcceptableValues: []string{"a"}}}
	everything, disks := NewFilterCheck(filters, all).Requests(), NewFilterCheck(filters, own).Requests()
	if len(everything) != 2 || len(disks) != 1 || disks[0].Key != everything[1].Key {
		t.Errorf("got %+v and %+v", everything, disks)
	}
}

// A parser of a service can keep an ID that the common one splits.
func TestFilterCheckKeepsParsedIDs(t *testing.T) {
	filters := []string{"acl=User:alice|read", "acl=User:bob|read"}
	s := &Service{ProviderName: "sample", Filter: []ResourceFilter{
		{ServiceName: "acl", FieldPath: "id", AcceptableValues: []string{"User:alice|read"}},
		{ServiceName: "acl", FieldPath: "id", AcceptableValues: []string{"User:bob|read"}},
	}}
	requests := NewFilterCheck(filters, s).Requests()
	if len(requests) != 2 || requests[0].Key == requests[1].Key {
		t.Errorf("got %+v", requests)
	}
}
