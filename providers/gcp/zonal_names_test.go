// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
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

func TestInstanceSelection(t *testing.T) {
	list := func(body string, filters ...string) ([]string, error) {
		client, err := compute.NewService(t.Context(), jsonServer(t, map[string]string{"/projects/demo/zones/us-central1-a/instances": body})...)
		if err != nil {
			t.Fatal(err)
		}
		g := InstancesGenerator{}
		g.SetProviderName("google")
		globalArgs(&g, "us-central1")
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
