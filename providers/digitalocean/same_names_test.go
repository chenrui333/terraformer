// SPDX-License-Identifier: Apache-2.0

package digitalocean

import (
	"slices"
	"testing"

	"github.com/digitalocean/godo"
)

// DigitalOcean does not require unique names for these types. Two of one name
// used to share an address, which stops the import.
func TestSameNames(t *testing.T) {
	droplets := &DropletGenerator{}
	droplets.Resources = droplets.createResources([]godo.Droplet{{ID: 1, Name: "web"}, {ID: 2, Name: "web"}, {ID: 3, Name: "db"}})
	snapshots := &VolumeSnapshotGenerator{}
	snapshots.Resources = snapshots.createResources([]godo.Snapshot{{ID: "s1", Name: "nightly"}, {ID: "s2", Name: "nightly"}})
	pools := &KubernetesClusterGenerator{}
	for _, id := range []string{"a", "b"} {
		pools.loadKubernetesNodePools(&godo.KubernetesCluster{ID: id, NodePools: []*godo.KubernetesNodePool{{ID: "pool-" + id, Name: "workers"}}})
	}
	addresses := func(s *DigitalOceanService) (got []string) {
		for _, r := range s.Resources {
			got = append(got, r.InstanceInfo.Id)
			if r.InstanceInfo.Id != r.InstanceInfo.Type+"."+r.ResourceName {
				t.Errorf("stale address %s for %s", r.InstanceInfo.Id, r.ResourceName)
			}
		}
		return got
	}
	droplets.InitialCleanup()
	droplets.PostRefreshCleanup()
	snapshots.InitialCleanup()
	snapshots.PostRefreshCleanup()
	pools.InitialCleanup()
	pools.PostRefreshCleanup()
	for _, tt := range []struct {
		service *DigitalOceanService
		want    []string
	}{
		{&droplets.DigitalOceanService, []string{"digitalocean_droplet.tfer--web_1", "digitalocean_droplet.tfer--web_2", "digitalocean_droplet.tfer--db"}},
		{&snapshots.DigitalOceanService, []string{"digitalocean_volume_snapshot.tfer--nightly_s1", "digitalocean_volume_snapshot.tfer--nightly_s2"}},
		{&pools.DigitalOceanService, []string{"digitalocean_kubernetes_node_pool.tfer--workers_pool-a", "digitalocean_kubernetes_node_pool.tfer--workers_pool-b"}},
	} {
		if got := addresses(tt.service); !slices.Equal(got, tt.want) {
			t.Errorf("want %v, got %v", tt.want, got)
		}
	}
	if err := droplets.ParseFilters([]string{"droplet=1"}); err != nil {
		t.Fatal(err)
	}
	droplets.SetProviderName("digitalocean")
	droplets.Resources = droplets.createResources([]godo.Droplet{{ID: 1, Name: "web"}, {ID: 2, Name: "web"}})
	droplets.InitialCleanup()
	droplets.PostRefreshCleanup()
	if got := addresses(&droplets.DigitalOceanService); !slices.Equal(got, []string{"digitalocean_droplet.tfer--web"}) {
		t.Errorf("a droplet changed its address for one that was filtered out: %v", got)
	}
}
