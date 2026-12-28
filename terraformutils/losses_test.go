// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"errors"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type hookedService struct {
	Service
	cleanup, convert func(*Service)
}

func (s *hookedService) PostRefreshCleanup() {
	if s.cleanup != nil {
		s.cleanup(&s.Service)
	}
	s.Service.PostRefreshCleanup()
}

func (s *hookedService) PostConvertHook() error {
	if s.convert != nil {
		s.convert(&s.Service)
	}
	return nil
}

func drop(ids ...string) func(*Service) {
	return func(s *Service) {
		s.Resources = slices.DeleteFunc(s.Resources, func(r Resource) bool { return slices.Contains(ids, r.InstanceState.ID) })
	}
}

func TestHooksCannotDropResourcesSilently(t *testing.T) {
	const typ = "example_disk"
	lost := func(n int) importreport.Skip {
		return importreport.Skip{Reason: importreport.ReasonUnexplained, Type: typ, Objects: n}
	}
	ready := importreport.Skip{Reason: importreport.ReasonNotReady, Type: typ, Objects: 1}
	for _, tc := range []struct {
		name             string
		filter           string
		cleanup, convert func(*Service)
		want             []importreport.Skip
	}{
		{name: "nothing"},
		{name: "after refresh", cleanup: drop("a", "c"), want: []importreport.Skip{lost(2)}},
		{name: "after conversion", convert: drop("b"), want: []importreport.Skip{lost(1)}},
		{name: "everything", convert: drop("a", "b", "c"), want: []importreport.Skip{lost(3)}},
		{name: "with a reason", cleanup: func(s *Service) {
			s.CountSkipped(importreport.ReasonNotReady, typ, "a")
			drop("a")(s)
		}, want: []importreport.Skip{ready}},
		{name: "with a reason for one of two", convert: func(s *Service) {
			s.CountSkipped(importreport.ReasonNotReady, typ, "a")
			drop("a", "b")(s)
		}, want: []importreport.Skip{ready, lost(1)}},
		{name: "with a reason without a type", convert: func(s *Service) {
			s.CountObjects(importreport.ReasonNotReady, "", 1)
			drop("a")(s)
		}, want: []importreport.Skip{{Reason: importreport.ReasonNotReady, Objects: 1}}},
		{name: "filtered", filter: "Type=disk;Name=size;Value=1"},
		{name: "filtered and lost", filter: "Type=disk;Name=size;Value=1", cleanup: drop("a", "b"), want: []importreport.Skip{lost(1)}},
		{name: "an ID filter is no reason", filter: "disk=a:b:c", cleanup: drop("a"), want: []importreport.Skip{lost(1)}},
		{name: "filtered with a parent", convert: func(s *Service) {
			s.CountFiltered(typ, 2)
			drop("a", "b")(s)
		}},
		{name: "renamed, reordered and copied", convert: func(s *Service) {
			for i := range s.Resources {
				s.Resources[i].ResourceName += "-new"
				s.Resources[i].InstanceState.ID += "-new"
			}
			slices.Reverse(s.Resources)
			s.Resources = slices.Clone(s.Resources)
		}},
		{name: "duplicate", convert: func(s *Service) {
			s.Resources[2].InstanceState.ID = "a" // like the first one, also in size
			s.Resources = slices.Delete(s.Resources, 2, 3)
		}},
		{name: "same ID below another parent", convert: func(s *Service) {
			s.Resources[1].InstanceState.ID = "a"
			s.Resources = slices.Delete(s.Resources, 1, 2)
		}, want: []importreport.Skip{lost(1)}},
		{name: "a filter reads too late", filter: "Type=disk;Name=size;Value=1", convert: func(s *Service) {
			delete(s.Resources[0].InstanceState.Attributes, "size")
			drop("a")(s)
		}, want: []importreport.Skip{lost(1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &hookedService{cleanup: tc.cleanup, convert: tc.convert}
			service.ProviderName = "example"
			if tc.filter != "" {
				if err := service.ParseFilters([]string{tc.filter}); err != nil {
					t.Fatal(err)
				}
			}
			for _, id := range []string{"a", "b", "c"} {
				size := "1"
				if id == "b" {
					size = "2"
				}
				service.Resources = append(service.Resources, NewResource(id, id, typ, "example", map[string]string{"size": size}, nil, nil))
			}
			report := importreport.New()
			report.BeginScope("example", 0, importreport.Output{})
			skips := report.RecognizeService("disks")
			service.CollectSkips(skips)
			mapping := NewProvidersMapping(nil)
			mapping.AddService("disks", service)
			mapping.CleanupProviders(t.Context(), report, 0)
			if got := skips.All(); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	// Without a report there is nothing to count.
	mapping := NewProvidersMapping(nil)
	mapping.AddService("disks", &hookedService{Service: Service{Resources: []Resource{NewSimpleResource("a", "a", typ, "example", nil)}}, convert: drop("a")})
	mapping.CleanupProviders(t.Context(), importreport.New(), 0)
}

// Another resource can contain the object, but it is not the one that the user
// asked for.
func TestRequestedDuplicatesAreNotExpected(t *testing.T) {
	const typ = "example_disk"
	for _, filters := range [][]string{nil, {"disk=a"}} {
		service := &Service{ProviderName: "example", Resources: []Resource{NewSimpleResource("a", "a", typ, "example", nil)}}
		if err := service.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		report := importreport.New()
		report.BeginScope("example", len(filters), importreport.Output{})
		skips := report.RecognizeService("disks")
		check := NewFilterCheck(filters, service)
		check.Discovered(service, skips)
		check.Kept(service)
		report.Requested("disks", check.Requests(), check.Types())
		report.ServiceDiscovered("disks", len(filters), 1)
		mapping := NewProvidersMapping(nil)
		mapping.AddService("disks", service)
		mapping.CheckFilters("disks", check)
		losses := mapping.CheckLosses(report)
		skips.Add(importreport.Skip{Reason: importreport.ReasonDuplicate, Type: typ, Objects: 1})
		losses(map[string][]Resource{"pools": {NewSimpleResource("a", "a", "example_pool", "example", nil)}})
		o := report.Outcome(importreport.Options{Strict: true})
		if o.Complete != (filters == nil) || o.Blocked() != (filters != nil) {
			t.Errorf("filters %v: complete %v, blocked %v", filters, o.Complete, o.Blocked())
		}
	}
}

// A failed hook has its own reason, whatever it dropped before.
func TestFailedHooksAreNotLosses(t *testing.T) {
	service := &failingHook{Service{ProviderName: "example", Resources: []Resource{NewSimpleResource("a", "a", "example_disk", "example", nil)}}}
	report := importreport.New()
	report.BeginScope("example", 0, importreport.Output{})
	skips := report.RecognizeService("disks")
	mapping := NewProvidersMapping(nil)
	mapping.AddService("disks", service)
	mapping.CleanupProviders(t.Context(), report, 0)
	if len(skips.All()) != 0 || !report.HasIncompleteSince(0) {
		t.Errorf("got %v", skips.All())
	}
}

type failingHook struct{ Service }

func (s *failingHook) PostConvertHook() error {
	s.Resources = nil
	return errors.New("failed")
}
