// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"slices"
	"strings"
	"testing"

	container "google.golang.org/api/container/v1beta1"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func discoverGKE(t *testing.T, region, response string, filters ...string) (*GkeGenerator, error) {
	t.Helper()
	client, err := container.NewService(t.Context(), jsonServer(t, map[string]string{
		"/v1beta1/projects/demo/locations/-/clusters": response,
	})...)
	if err != nil {
		t.Fatal(err)
	}
	g := &GkeGenerator{}
	g.SetProviderName("google")
	globalArgs(g, region)
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	if err := g.listClusters(client); err != nil {
		if len(g.Resources) != 0 {
			t.Errorf("failed discovery exposed %v", g.ids())
		}
		return g, err
	}
	g.InitialCleanup()
	return g, nil
}

func gkeListItem(location, name, extra string) string {
	return `{"name":"` + name + `","location":"` + location + `","nodePools":[{"name":"` + name + `"}]` + extra + `}`
}

func TestGKELocations(t *testing.T) {
	const east, west = "projects/demo/locations/us-east1/clusters/prod", "projects/demo/locations/us-west1-b/clusters/prod"
	const eastPool, westPool = "us-east1/prod/prod", "us-west1-b/prod/prod"
	inventory := `{"clusters":[` + strings.Join([]string{
		gkeListItem("us-east1", "prod", ""),
		gkeListItem("us-west1-b", "prod", ""),
		gkeListItem("us-east1-ai1a", "batch", ""),
		gkeListItem("us-east10-a", "edge", ""),
		gkeListItem("us-east1", "composer", `,"resourceLabels":{"goog-composer-environment":"etl"}`),
	}, ",") + `]}`
	for _, tt := range []struct {
		name, region string
		filters      []string
		want         []string
		wantErr      string
	}{
		{"region and its zones", "us-east1", nil, []string{"batch", "prod", eastPool, "us-east1-ai1a/batch/batch"}, ""},
		{"zone of a region", "us-west1", nil, []string{"prod", westPool}, ""},
		{"empty region", "europe-west1", nil, []string{}, ""},
		{"whole project", "", nil, []string{"batch", "edge", east, west, eastPool, westPool, "us-east1-ai1a/batch/batch", "us-east10-a/edge/edge"}, ""},
		{"short name in every location", "", []string{"container_cluster=prod", "container_node_pool=none"}, []string{east, west}, ""},
		{"untyped short name", "", []string{"Name=id;Value=prod"}, []string{east, west}, ""},
		{"full ID of a shared name", "", []string{"container_cluster=" + west, "container_node_pool=" + westPool}, []string{west, westPool}, ""},
		{"full ID of a unique name", "", []string{"container_cluster=projects/demo/locations/us-east10-a/clusters/edge", "container_node_pool=none"}, []string{"edge"}, ""},
		{"one of two regions", "us-east1", []string{"container_cluster=batch:edge", "container_node_pool=none"}, []string{"batch"}, ""},
		{"unknown name", "us-east1", []string{"container_cluster=missing", "container_node_pool=none"}, []string{}, ""},
		{"cluster outside the region", "us-east1", []string{"container_cluster=edge"}, nil, `google_container_cluster filter selects cluster "edge" outside region "us-east1"; use --regions=us-east10`},
		{"full ID outside the region", "us-east1", []string{"container_cluster=" + west}, nil, "--regions=us-west1"},
		{"pool outside the region", "us-east1", []string{"container_node_pool=" + westPool}, nil, "google_container_node_pool"},
		{"Composer cluster", "", []string{"container_cluster=composer"}, nil, "Cloud Composer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g, err := discoverGKE(t, tt.region, inventory, tt.filters...)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(importreport.ProviderFailure("discovery", err).Error(), tt.wantErr) {
					t.Fatalf("want guidance %q, got %v with %v", tt.wantErr, err, g.ids())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(tt.want)
			if got := g.ids(); !slices.Equal(got, tt.want) {
				t.Fatalf("want %v, got %v", tt.want, got)
			}
			addresses := map[string]bool{}
			for _, r := range g.Resources {
				if addresses[r.InstanceInfo.Id] || r.InstanceInfo.Id != r.InstanceInfo.Type+"."+r.ResourceName {
					t.Errorf("shared or stale address %s", r.InstanceInfo.Id)
				}
				addresses[r.InstanceInfo.Id] = true
			}
		})
	}
}

func TestGKEAddresses(t *testing.T) {
	addresses := func(region string) []string {
		g, err := discoverGKE(t, region, `{"clusters":[`+gkeListItem("us-east1", "prod", "")+`,`+gkeListItem("us-west1", "prod", "")+`,`+gkeListItem("us-west1", "dev", "")+`]}`)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, r := range g.Resources {
			names = append(names, r.ResourceName)
		}
		return names
	}
	if got, want := addresses("us-east1"), []string{"tfer--prod", "tfer--prod_prod"}; !slices.Equal(got, want) {
		t.Errorf("a unique cluster must keep its addresses %v, got %v", want, got)
	}
	want := []string{
		"tfer--us-east1-002F-prod", "tfer--us-east1-002F-prod_prod",
		"tfer--us-west1-002F-prod", "tfer--us-west1-002F-prod_prod",
		"tfer--dev", "tfer--dev_dev",
	}
	if got := addresses(""); !slices.Equal(got, want) {
		t.Errorf("want %v, got %v", want, got)
	}
}

func TestGKEMissingZones(t *testing.T) {
	for _, tt := range []struct {
		region, zone string
		fails        bool
	}{
		{"us-east1", "us-east1-b", true},
		{"us-east1", "us-east1", true},
		{"us-east1", "unrecognized", true},
		{"us-east1", "us-east10-b", false},
		{"", "us-east1-b", true},
	} {
		g, err := discoverGKE(t, tt.region, `{"clusters":[`+gkeListItem("us-east1-c", "prod", "")+`],"missingZones":["`+tt.zone+`"]}`)
		if tt.fails {
			if err == nil || !strings.Contains(importreport.ProviderFailure("discovery", err).Error(), "retry the import") {
				t.Errorf("region %q without %s returned a partial inventory %v: %v", tt.region, tt.zone, g.ids(), err)
			}
		} else if err != nil || len(g.Resources) != 2 {
			t.Errorf("region %q failed for %s in another region: %v", tt.region, tt.zone, err)
		}
	}
}

func TestGKENodePoolReferences(t *testing.T) {
	g, err := discoverGKE(t, "", `{"clusters":[`+gkeListItem("us-east1", "prod", "")+`,`+gkeListItem("us-west1", "prod", "")+`]}`,
		"container_cluster=projects/demo/locations/us-east1/clusters/prod")
	if err != nil {
		t.Fatal(err)
	}
	for i := range g.Resources {
		g.Resources[i].Item = map[string]interface{}{"cluster": "prod"}
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	got := map[string]interface{}{}
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "google_container_node_pool" {
			got[r.InstanceState.ID] = r.Item["cluster"]
		}
	}
	if len(got) != 2 || got["us-east1/prod/prod"] != "${google_container_cluster.tfer--us-east1-002F-prod.name}" || got["us-west1/prod/prod"] != "prod" {
		t.Errorf("node pools reference the wrong cluster: %v", got)
	}
}
