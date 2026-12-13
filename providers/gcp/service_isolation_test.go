// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/compute/v1"
)

func TestGCPServiceIsolation(t *testing.T) {
	var a, b GCPProvider
	if err := a.Init([]string{"global", "project-a", "beta"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Init([]string{"global", "project-b"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"networks", "disks", "gcs"} {
		t.Run(name, func(t *testing.T) {
			if err := a.InitService(name, true); err != nil {
				t.Fatal(err)
			}
			first := a.GetService()
			if err := first.ParseFilters([]string{"Name=id;Value=only-a"}); err != nil {
				t.Fatal(err)
			}
			first.SetResources([]terraformutils.Resource{terraformutils.NewSimpleResource("only-a", "a", "google_test", "google-beta", nil)})
			if err := b.InitService(name, false); err != nil {
				t.Fatal(err)
			}
			second := b.GetService()
			if first.GetArgs()["project"] != "project-a" || second.GetArgs()["project"] != "project-b" || len(second.GetResources()) != 0 {
				t.Fatal("second project reused first project's service state")
			}
			second.SetResources([]terraformutils.Resource{terraformutils.NewSimpleResource("only-b", "b", "google_test", "google", nil)})
			second.InitialCleanup()
			if len(second.GetResources()) != 1 || first.GetResources()[0].InstanceState.ID != "only-a" {
				t.Fatal("project resources or filters leaked")
			}
			if err := a.InitService(name, false); err != nil || len(a.GetService().GetResources()) != 0 {
				t.Fatalf("reselecting service did not start clean: %v", err)
			}
		})
	}
	catalog := a.GetSupportedService()
	delete(catalog, "networks")
	if b.GetSupportedService()["networks"] == nil {
		t.Fatal("mutating a returned catalog removed another project's service")
	}
}

func TestGCPZonalServiceRetry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/projects/project-a/zones/west-a/disks", "/projects/project-a/zones/west-b/disks":
			fmt.Fprint(w, `{"items":[{"name":"shared"}]}`)
		case "/projects/project-a/zones/broken/disks":
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	original := newComputeService
	t.Cleanup(func() { newComputeService = original })
	newComputeService = func(ctx context.Context) (*compute.Service, error) {
		return newTestComputeService(ctx, t, server.URL+"/"), nil
	}
	p := GCPProvider{projectName: "project-a", region: compute.Region{Zones: []string{"zones/west-a", "zones/broken"}}}
	if err := p.InitService("disks", false); err != nil {
		t.Fatal(err)
	}
	s := p.GetService()
	if err := s.InitResources(); err == nil || len(s.GetResources()) != 0 {
		t.Fatalf("failed pass exposed partial results: %v", err)
	}
	s.GetArgs()["region"] = compute.Region{Zones: []string{"zones/west-a", "zones/west-b"}}
	for range 2 {
		if err := s.InitResources(); err != nil {
			t.Fatal(err)
		}
		got := s.GetResources()
		if len(got) != 2 || got[0].InstanceState.ID != "west-a/shared" || got[1].InstanceState.ID != "west-b/shared" {
			t.Fatalf("unexpected zonal inventory: %v", got)
		}
	}
	if err := p.Init(nil); err == nil || p.GetService() != nil {
		t.Fatal("failed scope change retained a service")
	}
}
