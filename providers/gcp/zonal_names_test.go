// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/compute/v1"
)

// The same name can exist in several zones. Used alone as the ID, it made a
// filtered import keep only the first object.
func TestZonalNames(t *testing.T) {
	for _, tt := range []struct{ service, kind, collection string }{
		{"instances", "compute_instance", "instances"},
		{"instanceGroupManagers", "compute_instance_group_manager", "instanceGroupManagers"},
	} {
		prefix := func(zone string) string { return "projects/demo/zones/us-central1-" + zone + "/" + tt.collection + "/" }
		webA, webB := prefix("a")+"web", prefix("b")+"web"
		for _, variant := range []string{"", "beta"} {
			for name, want := range map[string][]string{
				"":                           {"db", webA, webB},
				tt.kind + "=web":             {webA, webB},
				"google_" + tt.kind + "=web": {webA, webB},
				"Name=id;Value=web":          {webA, webB},
				"Type=" + tt.kind + ";Name=zone;Value=us-central1-b": {webB},
				tt.kind + "=" + webB:               {webB},
				tt.kind + "=db":                    {"db"},
				tt.kind + "=" + prefix("a") + "db": {"db"},
				tt.kind + "=" + prefix("b") + "db": {},
			} {
				t.Run(tt.service+variant+"/"+name, func(t *testing.T) {
					client, err := compute.NewService(t.Context(), jsonServer(t, map[string]string{
						"/" + strings.TrimSuffix(prefix("a"), "/"): `{"items":[{"name":"web"},{"name":"db"}]}`,
						"/" + strings.TrimSuffix(prefix("b"), "/"): `{"items":[{"name":"web"}]}`,
					})...)
					if err != nil {
						t.Fatal(err)
					}
					original := newComputeService
					t.Cleanup(func() { newComputeService = original })
					newComputeService = func(context.Context) (*compute.Service, error) { return client, nil }
					p := GCPProvider{providerType: variant, projectName: "demo", region: compute.Region{Name: "us-central1", Zones: []string{"zones/us-central1-a", "zones/us-central1-b"}}}
					if err := p.InitService(tt.service, false); err != nil {
						t.Fatal(err)
					}
					g := p.GetService()
					if name != "" {
						if err := g.ParseFilters([]string{name}); err != nil {
							t.Fatal(err)
						}
					}
					if err := g.InitResources(); err != nil {
						t.Fatal(err)
					}
					g.InitialCleanup()
					g.PostRefreshCleanup()
					if got := resourceIDs(g.GetResources()); !slices.Equal(got, want) {
						t.Fatalf("want %v, got %v", want, got)
					}
					for _, r := range g.GetResources() {
						address := r.InstanceState.Attributes["name"]
						if address == "web" && len(want) > 1 {
							address = r.InstanceState.Attributes["zone"] + "/web"
						}
						if address = terraformutils.TfSanitize(address); r.ResourceName != address || r.InstanceInfo.Id != "google_"+tt.kind+"."+address {
							t.Errorf("want address %s, got %s", address, r.InstanceInfo.Id)
						}
					}
				})
			}
		}
	}
}

// An instance answers only for its own zone, whichever form of ID selects it.
func TestZonalNamesThatAreMissing(t *testing.T) {
	const a, b = "projects/demo/zones/us-central1-a/instances/web", "projects/demo/zones/us-central1-b/instances/web"
	for filter, want := range map[string][]string{
		"compute_instance=" + b + ":" + a: {a},
		"compute_instance=" + a + ":web":  {a, "web"},
		"compute_instance=web:" + b:       {"web"},
	} {
		g, skips := &InstancesGenerator{}, &importreport.Skips{}
		g.SetProviderName("google")
		g.CollectSkips(skips)
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		check := terraformutils.NewFilterCheck([]string{filter}, g)
		g.Resources = []terraformutils.Resource{terraformutils.NewResource("web", "web", "google_compute_instance", "google",
			map[string]string{"name": "web", "project": "demo", "zone": "us-central1-a"}, nil, nil)}
		check.Discovered(g, skips)
		g.InitialCleanup()
		check.Kept(g)
		var found []string
		for _, request := range check.Requests() {
			if request.Found {
				found = append(found, request.ID)
			}
		}
		if !slices.Equal(found, want) {
			t.Errorf("%s: found %v, want %v", filter, found, want)
		}
	}
}

// Runs every registered Compute service, so that a new zonal one cannot use the
// name alone as its ID. The server puts one object of the same name anywhere.
func TestEveryZonalServiceKeepsEqualNames(t *testing.T) {
	// The generator gives every zonal service the client below. The others
	// must stop before they find real credentials.
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", filepath.Join(t.TempDir(), "missing"))
	services := computeServiceFactories()
	services["instances"] = serviceFactories["instances"]
	zonal := 0
	for service := range services {
		t.Run(service, func(t *testing.T) {
			zones := map[string]bool{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, zone, ok := strings.Cut(r.URL.Path, "/zones/"); ok {
					zones[zone] = true
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"items":[{"name":"web"}]}`)
			}))
			defer server.Close()
			client := newTestComputeService(t.Context(), t, server.URL+"/")
			original := newComputeService
			defer func() { newComputeService = original }()
			stubbed := false
			newComputeService = func(context.Context) (*compute.Service, error) {
				stubbed = true
				return client, nil
			}

			p := GCPProvider{projectName: "demo", region: compute.Region{Name: "us-central1", Zones: []string{"zones/us-central1-a", "zones/us-central1-b"}}}
			if err := p.InitService(service, false); err != nil {
				t.Fatal(err)
			}
			g := p.GetService()
			if err := g.ParseFilters([]string{"Name=name;Value=web"}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); !stubbed {
				return
			} else if err != nil {
				t.Fatal(err)
			}
			if len(zones) == 0 {
				return
			}
			zonal++
			g.InitialCleanup()
			g.PostRefreshCleanup()
			ids, addresses := map[string]bool{}, map[string]bool{}
			for _, r := range g.GetResources() {
				ids[r.InstanceState.ID] = true
				addresses[r.InstanceInfo.Id] = true
			}
			if len(zones) != 2 || len(ids) != 2 || len(addresses) != 2 {
				t.Errorf("%d IDs and %d addresses for one name in %d zones", len(ids), len(addresses), len(zones))
			}
		})
	}
	if zonal == 0 {
		t.Error("no service lists by zone")
	}
}

func TestInstanceSelection(t *testing.T) {
	var skips *importreport.Skips
	list := func(body string, filters ...string) ([]string, error) {
		client, err := compute.NewService(t.Context(), jsonServer(t, map[string]string{"/projects/demo/zones/us-central1-a/instances": body})...)
		if err != nil {
			t.Fatal(err)
		}
		g := InstancesGenerator{}
		g.SetProviderName("google")
		globalArgs(&g, "us-central1")
		skips = &importreport.Skips{}
		g.CollectSkips(skips)
		if err := g.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		rows, err := g.createResources(t.Context(), client.Instances.List("demo", "us-central1-a"), "us-central1-a")
		return resourceIDs(rows), err
	}
	const items = `{"items":[{"name":"gke-prod-pool-1"},{"name":"web"}]`
	if got, err := list(items + `}`); err != nil || !slices.Equal(got, []string{"web"}) {
		t.Errorf("GKE nodes must be left to their node pool: %v, %v", got, err)
	}
	// A user can choose the name. Only the label of GKE proves its owner.
	want := []importreport.Skip{
		{Reason: importreport.ReasonProviderManaged, Type: "google_compute_instance", Objects: 1},
		{Reason: importreport.ReasonUnsupported, Type: "google_compute_instance", Objects: 1},
	}
	if _, err := list(`{"items":[{"name":"gke-bastion"},{"name":"gke-prod-pool-2","labels":{"goog-gke-node":""}}]}`); err != nil || !slices.Equal(skips.All(), want) {
		t.Errorf("counted %v, want %v: %v", skips.All(), want, err)
	}
	for _, id := range []string{"gke-prod-pool-1", "projects/demo/zones/us-central1-a/instances/gke-prod-pool-1"} {
		if got, err := list(items+`}`, "compute_instance="+id); err == nil || !strings.Contains(err.Error(), "GKE") {
			t.Errorf("selecting %s returned %v: %v", id, got, err)
		}
	}
	if got, err := list(items+`}`, "compute_instance=gke-prod-pool-1", "Type=compute_instance;Name=zone;Value=us-central1-b"); err != nil {
		t.Errorf("a zone filter that excludes the node still failed with %v: %v", got, err)
	}
	if got, err := list(items + `,"nextPageToken":"again"}`); err == nil || !strings.Contains(err.Error(), "repeated page token") {
		t.Errorf("repeated token returned %v: %v", got, err)
	}
}
