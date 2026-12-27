// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestServiceBatchInterleavesUnequalServices(t *testing.T) {
	p := NewProvidersMapping(nil)
	a := &Service{Resources: make([]Resource, 3)}
	b := &Service{Resources: make([]Resource, 1)}
	p.AddService("b", b)
	p.AddService("a", a)
	p.AddService("empty", &Service{})
	rows, _ := p.refreshBatch()
	want := []*Resource{&a.Resources[0], &b.Resources[0], &a.Resources[1], &a.Resources[2]}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d", len(rows), len(want))
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Fatalf("unexpected refresh order at index %d", i)
		}
	}
}

func TestServiceBatchOwnsRefreshAndCleanup(t *testing.T) {
	p := NewProvidersMapping(nil)
	first := &Service{Resources: []Resource{
		NewSimpleResource("1", "one", "demo_item", "demo", nil),
		NewSimpleResource("2", "two", "demo_item", "demo", nil),
		NewSimpleResource("3", "three", "demo_item", "demo", nil),
	}}
	second := &Service{Resources: []Resource{NewSimpleResource("4", "four", "demo_other", "demo", nil)}}
	p.AddService("items", first)
	p.AddService("empty", &Service{})
	p.AddService("other", second)
	if got := p.GetServices(); !slices.Equal(got, []string{"empty", "items", "other"}) {
		t.Fatalf("service names = %v", got)
	}
	rows, owners := p.refreshBatch()
	if len(rows) != 4 || len(owners) != 4 {
		t.Fatalf("refresh batch = %d rows, %d owners", len(rows), len(owners))
	}
	for _, r := range rows {
		if r.InstanceState.ID == "4" {
			if owners[r] != "other" {
				t.Fatalf("wrong owner: %s", owners[r])
			}
		} else if owners[r] != "items" {
			t.Fatalf("wrong owner: %s", owners[r])
		}
		r.Item = map[string]any{"id": r.InstanceState.ID}
	}
	p.retain(map[*Resource]bool{&first.Resources[2]: true, &first.Resources[1]: true})
	got := p.GetResourcesByService()
	if len(got) != 3 || len(got["other"]) != 0 || len(got["items"]) != 2 || got["items"][0].Item["id"] != "2" || got["items"][1].Item["id"] != "3" {
		t.Fatal("refresh lost ownership, modified discovery order or discarded an empty service")
	}
	got["items"][0] = Resource{}
	if first.Resources[0].InstanceState == nil || first.Resources[0].InstanceState.ID != "2" {
		t.Fatal("post-processing modified the generator's resource slice")
	}
	first.SetResources([]Resource{NewSimpleResource("5", "five", "demo_item", "demo", nil)})
	p.CleanupProviders(t.Context(), importreport.New(), 0)
	if after := p.GetResourcesByService()["items"]; len(after) != 1 || after[0].InstanceState.ID != "5" {
		t.Fatal("stale resource index after replacing service slice")
	}
}

type failingConversionService struct{ Service }

func (*failingConversionService) PostConvertHook() error { return errors.New("invalid conversion") }

func TestCleanupPropagatesConversionFailure(t *testing.T) {
	p := NewProvidersMapping(nil)
	p.AddService("vpc", &failingConversionService{})
	report := importreport.New()
	p.CleanupProviders(t.Context(), report, 0)
	if len(report.Events) != 1 || report.Events[0].Service != "vpc" || report.Events[0].Category != importreport.CategoryConvert || !report.HasFailures() {
		t.Fatalf("missing hook failure: %+v", report.Events)
	}
}

type crashingService struct {
	Service
	where string
}

func (s *crashingService) PostRefreshCleanup() {
	if s.where == "cleanup" {
		panic("a value of the user")
	}
}

func (s *crashingService) PostConvertHook() error {
	_ = s.Resources[0].Item["environment"].(map[string]any)
	return nil
}

func TestCrashingHookFailsOnlyItsService(t *testing.T) {
	for _, where := range []string{"cleanup", "hook"} {
		p := NewProvidersMapping(nil)
		r := NewSimpleResource("id", "name", "demo_item", "demo", nil)
		p.AddService("lambda", &crashingService{Service: Service{Resources: []Resource{r}}, where: where})
		report := importreport.New()
		p.CleanupProviders(t.Context(), report, 0)
		if len(report.Events) != 1 || report.Events[0].Service != "lambda" || report.Events[0].Reason != importreport.ReasonInternal {
			t.Fatalf("%s: missing crash: %+v", where, report.Events)
		}
		if text := report.Events[0].Error; !strings.Contains(text, "crashed") || strings.Contains(text, "a value of the user") {
			t.Errorf("%s: unclear or unsafe error: %s", where, text)
		}
	}
}

func BenchmarkServiceBatch(b *testing.B) {
	p := NewProvidersMapping(nil)
	s := &Service{Resources: make([]Resource, 1000)}
	for i := range s.Resources {
		id := strconv.Itoa(i)
		s.Resources[i] = NewSimpleResource(id, id, "demo_item", "demo", nil)
	}
	p.AddService("items", s)
	b.ReportAllocs()
	for b.Loop() {
		rows, owners := p.refreshBatch()
		if len(rows) != 1000 || owners[rows[0]] != "items" {
			b.Fatal("incorrect refresh batch")
		}
	}
}

type namingService struct {
	Service
	seen []string
}

func (s *namingService) PostConvertHook() error {
	for _, r := range s.Resources {
		s.seen = append(s.seen, r.ResourceName)
	}
	return nil
}

func TestNamesAreSeparatedAfterFilters(t *testing.T) {
	run := func(filters ...string) []string {
		row := func(id, env string) Resource {
			return NewResource(id, "web", "demo_item", "demo", map[string]string{"id": id, "env": env}, nil, nil)
		}
		service := &namingService{Service: Service{Resources: []Resource{row("1", "prod"), row("2", "test")}}}
		if err := service.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		service.InitialCleanup()
		p := NewProvidersMapping(nil)
		p.AddService("items", service)
		p.CleanupProviders(t.Context(), importreport.New(), 0)
		return service.seen
	}
	if got := run("Name=env;Value=prod"); len(got) != 1 || got[0] != "tfer--web" {
		t.Errorf("a name that is unique in the output became %v", got)
	}
	// Hooks build references, so they must see the final names.
	if got := run(); len(got) != 2 || got[0] != "tfer--web-6b86b273ff34fce1" || got[1] != "tfer--web-d4735e3a265e16ee" {
		t.Errorf("hooks saw the names %v", got)
	}
}
