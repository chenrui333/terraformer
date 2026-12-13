// SPDX-License-Identifier: Apache-2.0

package openstack

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/gophercloud/gophercloud/v2"
)

func TestBlockStorageVolumeDiscovery(t *testing.T) {
	for _, tc := range []struct {
		version int
		want    string
		path    string
		field   string
	}{
		{3, "openstack_blockstorage_volume_v3", "/volumes/detail", "name"},
		{2, "openstack_blockstorage_volume_v2", "/volumes/detail", "name"},
		{1, "openstack_blockstorage_volume_v1", "/volumes", "display_name"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			server := httptest.NewUnstartedServer(nil)
			server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Query().Get("marker") == "first" {
					fmt.Fprint(w, `{"volumes":[{"id":"second"}]}`)
					return
				}
				fmt.Fprintf(w, `{"volumes":[{"id":"first",%q:"disk"}],"volumes_links":[{"rel":"next","href":"%s%s?marker=first"}]}`, tc.field, server.URL, tc.path)
			})
			server.Start()
			defer server.Close()
			var next int
			provider := &gophercloud.ProviderClient{EndpointLocator: func(eo gophercloud.EndpointOpts) (string, error) {
				if eo.Version != next || eo.Region != "RegionOne" {
					t.Fatalf("unexpected endpoint lookup: %+v", eo)
				}
				next--
				if eo.Version != tc.version {
					return "", &gophercloud.ErrEndpointNotFound{}
				}
				return server.URL + "/", nil
			}}
			for _, filter := range []string{tc.want + "=second", "blockstorage=second", "openstack_blockstorage=second"} {
				next = 3
				var g BlockStorageGenerator
				if err := g.ParseFilters([]string{filter}); err != nil {
					t.Fatal(err)
				}
				if err := g.loadVolumes(provider, gophercloud.EndpointOpts{Region: "RegionOne"}); err != nil {
					t.Fatal(err)
				}
				if len(g.Resources) != 2 || g.Resources[0].ResourceName != terraformutils.TfSanitize("disk") || g.Resources[1].ResourceName != terraformutils.TfSanitize("second") {
					t.Fatalf("unexpected volume names: %+v", g.Resources)
				}
				g.InitialCleanup()
				if len(g.Resources) != 1 || g.Resources[0].InstanceInfo.Type != tc.want || g.Resources[0].InstanceState.ID != "second" {
					t.Fatalf("%s: expected only the second volume, got %d resources", filter, len(g.Resources))
				}
			}
		})
	}
}

func TestBlockStorageDoesNotDowngradeOnFailure(t *testing.T) {
	denied := errors.New("catalog denied")
	provider := &gophercloud.ProviderClient{EndpointLocator: func(eo gophercloud.EndpointOpts) (string, error) {
		if eo.Version != 3 {
			t.Fatal("unexpected fallback after catalog failure")
		}
		return "", denied
	}}
	var g BlockStorageGenerator
	if err := g.loadVolumes(provider, gophercloud.EndpointOpts{}); !errors.Is(err, denied) {
		t.Fatalf("expected catalog failure, got %v", err)
	}
	provider.EndpointLocator = func(gophercloud.EndpointOpts) (string, error) { return "", nil }
	if err := g.ParseFilters([]string{"blockstorage_volume_v2=selected"}); err != nil {
		t.Fatal(err)
	}
	if err := g.loadVolumes(provider, gophercloud.EndpointOpts{}); err == nil || !strings.Contains(err.Error(), "openstack_blockstorage_volume_v3") {
		t.Fatalf("expected mismatched filter diagnostic, got %v", err)
	}
}

func TestBlockStorageLegacySchema(t *testing.T) {
	g := BlockStorageGenerator{volumeType: volumeV2}
	schema := &providerproto.GetProviderSchemaResponse{ResourceTypes: map[string]configschema.Schema{
		volumeV3: {Block: configschema.EmptyBlock()},
	}}
	if err := g.checkVolumeSchema(schema); err == nil || !strings.Contains(err.Error(), volumeV2) || !strings.Contains(err.Error(), "1.54.1") {
		t.Fatalf("expected legacy provider guidance, got %v", err)
	}
	schema.ResourceTypes[volumeV2] = configschema.Schema{Block: configschema.EmptyBlock()}
	if err := g.checkVolumeSchema(schema); err != nil {
		t.Fatal(err)
	}
}
