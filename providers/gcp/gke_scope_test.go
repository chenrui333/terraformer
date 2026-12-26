// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/compute/v1"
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
	g.PostRefreshCleanup()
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
		{"cluster outside the region", "us-east1", []string{"container_cluster=edge"}, nil, `google_container_cluster filter selects cluster "edge" outside the selected regions; use --regions=us-east10`},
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
	addresses := func(region string, filters ...string) []string {
		g, err := discoverGKE(t, region, `{"clusters":[`+gkeListItem("us-east1", "prod", "")+`,`+gkeListItem("us-west1", "prod", "")+`,`+gkeListItem("us-west1", "dev", "")+`]}`, filters...)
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
	// An object whose namesake is filtered out keeps the address it always had.
	for _, filters := range [][]string{
		{"container_cluster=projects/demo/locations/us-west1/clusters/prod", "container_node_pool=us-west1/prod/prod"},
		{"Type=container_cluster;Name=location;Value=us-west1", "container_cluster=prod", "Type=container_node_pool;Name=location;Value=us-west1", "container_node_pool=us-east1/prod/prod:us-west1/prod/prod"},
	} {
		if got, want := addresses("", filters...), []string{"tfer--prod", "tfer--prod_prod"}; !slices.Equal(got, want) {
			t.Errorf("%v: want %v, got %v", filters, want, got)
		}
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
	if len(got) != 2 || got["us-east1/prod/prod"] != "${google_container_cluster.tfer--prod.name}" || got["us-west1/prod/prod"] != "prod" {
		t.Errorf("node pools reference the wrong cluster: %v", got)
	}
}

// One command imports each selected region on its own.
func TestGKESelectedRegions(t *testing.T) {
	inventory := `{"clusters":[` + gkeListItem("us-east1", "east", "") + `,` + gkeListItem("us-west1-b", "west", "") + `,` + gkeListItem("us-south1", "south", "") + `]%s}`
	pass := func(region string, regions []string, missing, filter string) ([]string, error) {
		client, err := container.NewService(t.Context(), jsonServer(t, map[string]string{
			"/v1beta1/projects/demo/locations/-/clusters": fmt.Sprintf(inventory, missing),
		})...)
		if err != nil {
			t.Fatal(err)
		}
		p := GCPProvider{Regions: regions}
		if err := p.Init([]string{"global", "demo"}); err != nil {
			t.Fatal(err)
		}
		if region != "global" {
			p.region = compute.Region{Name: region}
		}
		if err := p.InitService("gke", false); err != nil {
			t.Fatal(err)
		}
		g := p.GetService().(*GCPFacade).service.(*GkeGenerator)
		if filter != "" {
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		if err := g.listClusters(client); err != nil {
			return nil, err
		}
		g.InitialCleanup()
		var names []string
		for _, r := range g.Resources {
			if r.InstanceInfo.Type == "google_container_cluster" {
				names = append(names, r.InstanceState.ID)
			}
		}
		return names, nil
	}
	for _, tt := range []struct {
		name, missing, filter string
		regions               []string
		want                  map[string][]string
		wantErr               string
	}{
		{"two regions", "", "", []string{"us-east1", "us-west1"}, map[string][]string{"us-east1": {"east"}, "us-west1": {"west"}}, ""},
		{"cluster of the second region", "", "container_cluster=west", []string{"us-east1", "us-west1"}, map[string][]string{"us-west1": {"west"}}, ""},
		{"node pool of the second region", "", "container_node_pool=us-west1-b/west/west", []string{"us-east1", "us-west1"}, map[string][]string{"us-east1": {"east"}, "us-west1": {"west"}}, ""},
		{"one selected, one not", "", "container_cluster=west:south", []string{"us-east1", "us-west1"}, map[string][]string{"us-west1": {"west"}}, ""},
		{"no selected region", "", "container_cluster=south", []string{"us-east1", "us-west1"}, nil, "use --regions=us-south1"},
		{"global and a region", "", "", []string{"global", "us-east1"}, map[string][]string{"global": {"west", "south"}, "us-east1": {"east"}}, ""},
		{"region and global", "", "container_cluster=west", []string{"us-east1", "global"}, map[string][]string{"global": {"west"}}, ""},
		{"global, filter in a region", "", "container_cluster=east", []string{"global", "us-east1"}, map[string][]string{"us-east1": {"east"}}, ""},
		{"missing zone in the listed region", `,"missingZones":["us-east1-c"]`, "", []string{"global", "us-east1"}, map[string][]string{"global": {"west", "south"}}, "retry the import"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, region := range tt.regions {
				got, err := pass(region, tt.regions, tt.missing, tt.filter)
				if _, ok := tt.want[region]; tt.wantErr != "" && !ok {
					if err == nil || !strings.Contains(importreport.ProviderFailure("discovery", err).Error(), tt.wantErr) {
						t.Errorf("%s: want %q, got %v: %v", region, tt.wantErr, got, err)
					}
				} else if err != nil || !slices.Equal(got, tt.want[region]) {
					t.Errorf("%s: want %v, got %v: %v", region, tt.want[region], got, err)
				}
			}
		})
	}
}

// Cloud Composer owns its clusters. One of them must not stop the import of a
// user's cluster that has the same name.
func TestGKEComposerNamesakes(t *testing.T) {
	const composer = `,"resourceLabels":{"goog-composer-environment":"etl"}`
	const prod = "projects/demo/locations/%s/clusters/prod"
	inventory := `{"clusters":[` + strings.Join([]string{
		gkeListItem("us-west1", "prod", composer),
		gkeListItem("us-east1", "prod", ""),
		gkeListItem("us-east1-b", "prod", composer),
		gkeListItem("us-east1", "etl", composer),
		gkeListItem("us-west1", "jobs", composer),
	}, ",") + `]}`
	for _, tt := range []struct {
		name, region string
		filters      []string
		want         []string
		refused      bool
	}{
		{"shared name in one region", "us-east1", []string{"container_cluster=prod"}, []string{"prod"}, false},
		{"shared name in every location", "", []string{"container_cluster=prod"}, []string{"prod"}, false},
		{"name field", "", []string{"Type=container_cluster;Name=name;Value=prod"}, []string{"prod"}, false},
		{"location filter", "", []string{"container_cluster=prod", "Type=container_cluster;Name=location;Value=us-east1"}, []string{"prod"}, false},
		{"location filter leaves only Composer", "", []string{"container_cluster=prod", "Type=container_cluster;Name=location;Value=us-west1"}, nil, true},
		{"location filter leaves nothing", "", []string{"container_cluster=etl", "Type=container_cluster;Name=location;Value=us-west1"}, []string{}, false},
		{"full ID of the user's cluster", "", []string{"container_cluster=" + fmt.Sprintf(prod, "us-east1")}, []string{"prod"}, false},
		{"full ID of a Composer cluster", "", []string{"container_cluster=prod:" + fmt.Sprintf(prod, "us-east1-b")}, nil, true},
		{"one name is only Composer", "us-east1", []string{"container_cluster=prod:etl"}, nil, true},
		{"other name is outside the region", "us-east1", []string{"container_cluster=prod:jobs"}, []string{"prod"}, false},
		{"only a Composer cluster outside the region", "us-east1", []string{"container_cluster=jobs"}, nil, true},
		{"no filter", "us-west1", nil, []string{}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g, err := discoverGKE(t, tt.region, inventory, append(tt.filters, "container_node_pool=none")...)
			if tt.refused {
				if err == nil || !strings.Contains(err.Error(), "Cloud Composer") {
					t.Fatalf("want refusal, got %v: %v", g.ids(), err)
				}
			} else if err != nil || !slices.Equal(g.ids(), tt.want) {
				t.Fatalf("want %v, got %v: %v", tt.want, g.ids(), err)
			}
		})
	}
	g := &GkeGenerator{}
	globalArgs(g, "us-west1")
	g.GetArgs()["regions"] = []string{"us-west1", "us-east1"}
	if err := g.ParseFilters([]string{"container_cluster=prod"}); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{"goog-composer-environment": "etl"}
	if got, err := g.selectClusters([]*container.Cluster{{Name: "prod", Location: "us-west1", ResourceLabels: labels}, {Name: "prod", Location: "us-east1"}}); err != nil || len(got) != 0 {
		t.Errorf("the pass without the user's cluster must leave it to the other: %v, %v", got, err)
	}
}
