// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/compute/v1"
)

// --regions=global is the default. A service of a region must neither look
// empty then nor stop an import of all services.
func TestGlobalPassReportsRegionalServices(t *testing.T) {
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", t.TempDir()+"/missing.json")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer server.Close()
	original := newComputeService
	defer func() { newComputeService = original }()
	newComputeService = func(ctx context.Context) (*compute.Service, error) {
		return newTestComputeService(ctx, t, server.URL+"/"), nil
	}
	unread := func(kinds ...string) []importreport.Skip {
		var skips []importreport.Skip
		for _, kind := range kinds {
			skips = append(skips, importreport.Skip{Reason: importreport.ReasonOperatorInput, Type: kind, Unselected: 1})
		}
		return skips
	}
	for service, want := range map[string][]importreport.Skip{
		"addresses":      unread("google_compute_address"),
		"cloudFunctions": unread("google_cloudfunctions2_function", "google_cloudfunctions_function"),
		"cloudRun":       unread("google_cloud_run_v2_service"),
		"cloudtasks":     unread("google_cloud_tasks_queue"),
		"dataProc":       unread("google_dataproc_cluster"),
		"disks":          unread("google_compute_disk"),
		"instances":      unread("google_compute_instance"),
		"memoryStore":    unread("google_redis_instance"),
		"routers":        unread("google_compute_router", "google_compute_router_nat"),
		"schedulerJobs":  unread("google_cloud_scheduler_job"),
	} {
		for _, regions := range [][]string{nil, {"global"}, {"global", "us-central1"}} {
			p := GCPProvider{projectName: "demo", Regions: regions}
			if err := p.InitService(service, false); err != nil {
				t.Fatal(err)
			}
			var skips importreport.Skips
			g := p.GetService()
			g.CollectSkips(&skips)
			if err := g.InitResources(); err != nil {
				t.Errorf("%s with %v: %v", service, regions, err)
			}
			if len(regions) > 1 {
				want = nil // the other pass reads them
			}
			if got := skips.All(); !slices.Equal(got, want) || len(g.GetResources()) != 0 {
				t.Errorf("%s with %v: got %v, want %v", service, regions, got, want)
			}
		}
	}

	// A region reaches the service, which has no credentials here.
	p := GCPProvider{projectName: "demo", region: compute.Region{Name: "us-central1", Zones: []string{"zones/us-central1-a"}}}
	if err := p.InitService("memoryStore", false); err != nil {
		t.Fatal(err)
	}
	if err := p.GetService().InitResources(); err == nil {
		t.Errorf("did not read the region: %v", err)
	}
}

// A filter for one of the types leaves the other out, as in a regional pass.
func TestGlobalPassReportsSelectedRouterTypes(t *testing.T) {
	for _, providerType := range []string{"", "beta"} {
		for filter, want := range map[string]string{
			"compute_router_nat=demo/us-central1/edge/nat": "google_compute_router_nat",
			"compute_router=edge":                          "google_compute_router",
		} {
			p := GCPProvider{projectName: "demo", providerType: providerType}
			if err := p.InitService("routers", false); err != nil {
				t.Fatal(err)
			}
			var skips importreport.Skips
			g := p.GetService()
			g.CollectSkips(&skips)
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			if got := skips.All(); len(got) != 1 || got[0].Type != want {
				t.Errorf("%q %s: got %v, want %s", providerType, filter, got, want)
			}
		}
	}
}

func TestRegionalServicesExist(t *testing.T) {
	for service := range regionalServices {
		if serviceFactories[service] == nil {
			t.Errorf("%s is not a service", service)
		}
	}
}
