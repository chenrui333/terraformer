// SPDX-License-Identifier: Apache-2.0

package openstack

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/gophercloud/gophercloud/v2"
)

// computeAPI serves two pages with one server each. Both servers share a
// volume, whose first attachment belongs to the first server.
func computeAPI(t *testing.T, volumeStatus int, cinder error) (*gophercloud.ProviderClient, gophercloud.EndpointOpts) {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/servers/detail" && r.URL.Query().Get("marker") == "":
			fmt.Fprintf(w, `{"servers":[{"id":"s1","name":"one","os-extended-volumes:volumes_attached":[{"id":"shared"}]}],"servers_links":[{"rel":"next","href":"%s/servers/detail?marker=s1"}]}`, server.URL)
		case r.URL.Path == "/servers/detail":
			fmt.Fprint(w, `{"servers":[{"id":"s2","name":"two","os-extended-volumes:volumes_attached":[{"id":"shared"}]}]}`)
		case r.URL.Path == "/volumes/shared" && volumeStatus == http.StatusOK:
			fmt.Fprint(w, `{"volume":{"id":"shared","name":"data","attachments":[{"server_id":"s1","device":"/dev/vdb"},{"server_id":"s2","device":"/dev/vdc"}]}}`)
		case r.URL.Path == "/volumes/shared":
			w.WriteHeader(volumeStatus)
		default:
			http.NotFound(w, r)
		}
	})
	server.Start()
	t.Cleanup(server.Close)
	provider := &gophercloud.ProviderClient{EndpointLocator: func(eo gophercloud.EndpointOpts) (string, error) {
		if eo.Version == 3 && cinder != nil {
			return "", cinder
		}
		return server.URL + "/", nil
	}}
	return provider, gophercloud.EndpointOpts{Region: "RegionOne"}
}

func loadServers(t *testing.T, volumeStatus int, cinder error) (*ComputeGenerator, *importreport.Skips, error) {
	t.Helper()
	g, skips := &ComputeGenerator{}, &importreport.Skips{}
	g.SetProviderName("openstack")
	g.CollectSkips(skips)
	provider, eo := computeAPI(t, volumeStatus, cinder)
	return g, skips, g.loadServers(provider, eo)
}

func TestComputeKeepsVolumeAttachments(t *testing.T) {
	g, skips, err := loadServers(t, http.StatusOK, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range g.Resources {
		ids = append(ids, r.InstanceState.ID+" "+strings.TrimPrefix(r.ResourceName, "tfer--"))
	}
	if want := []string{"s1/shared onevdb", "s1 one", "s2/shared twovdc", "s2 two"}; !slices.Equal(ids, want) || len(skips.All()) != 0 {
		t.Errorf("got %q and skips %v, want %q", ids, skips.All(), want)
	}
}

func TestComputeFailsWithoutAttachedVolume(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		if g, _, err := loadServers(t, status, nil); !gophercloud.ResponseCodeIs(err, status) || len(g.Resources) != 0 {
			t.Errorf("HTTP %d: got %v and %d resources, want the error and none", status, err, len(g.Resources))
		}
	}
	denied := errors.New("catalog denied")
	if _, _, err := loadServers(t, http.StatusOK, denied); !errors.Is(err, denied) {
		t.Errorf("catalog: got %v, want the error", err)
	}
}

func TestComputeReportsUnreadableAttachments(t *testing.T) {
	const attachment = "openstack_compute_volume_attach_v2"
	for name, tc := range map[string]struct {
		status int
		cinder error
		want   importreport.Skip
	}{
		"invisible volume": {http.StatusNotFound, nil, importreport.Skip{Reason: importreport.ReasonPermission, Type: attachment, Objects: 2}},
		"no Cinder v3":     {http.StatusOK, &gophercloud.ErrEndpointNotFound{}, importreport.Skip{Reason: importreport.ReasonUnsupported, Type: attachment, Objects: 2}},
	} {
		g, skips, err := loadServers(t, tc.status, tc.cinder)
		if err != nil || len(g.Resources) != 2 || !slices.Equal(skips.All(), []importreport.Skip{tc.want}) {
			t.Errorf("%s: got %d resources, skips %v and %v; want both servers and %v", name, len(g.Resources), skips.All(), err, tc.want)
		}
	}
}

func TestVolumeAttachmentsOfServersWithOneName(t *testing.T) {
	row := func(id, name, kind string) terraformutils.Resource {
		r := terraformutils.NewSimpleResource(id, name, kind, "openstack", nil)
		r.Item = map[string]any{}
		if server, volume, ok := strings.Cut(id, "/"); ok {
			r.Item = map[string]any{"instance_id": server, "volume_id": volume, "device": "/dev/vdb"}
		}
		return r
	}
	g := &ComputeGenerator{}
	g.Resources = []terraformutils.Resource{
		row("s1/v1", "webvdb", volumeAttachment), row("s1/v2", "webvdc", volumeAttachment), row("s1", "web", "openstack_compute_instance_v2"),
		row("s2/v3", "webvdb", volumeAttachment), row("s2", "web", "openstack_compute_instance_v2"),
	}
	terraformutils.SeparateAddresses(g.Resources)
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	first, second, other := g.Resources[0], g.Resources[1], g.Resources[3]
	for _, tc := range []struct{ attachment, server terraformutils.Resource }{{first, g.Resources[2]}, {second, g.Resources[2]}, {other, g.Resources[4]}} {
		if got, want := tc.attachment.Item["instance_id"], "${openstack_compute_instance_v2."+tc.server.ResourceName+".id}"; got != want {
			t.Errorf("instance_id = %v, want %s", got, want)
		}
	}
	if g.Resources[2].ResourceName == g.Resources[4].ResourceName || first.ResourceName == other.ResourceName || first.Item["volume_id"] != "v1" {
		t.Errorf("addresses are not separate or a volume is not literal: %v", g.Resources)
	}
	if !reflect.DeepEqual(second.Item["depends_on"], []string{volumeAttachment + "." + first.ResourceName}) || first.Item["depends_on"] != nil || other.Item["depends_on"] != nil {
		t.Errorf("wrong order: %v, %v, %v", first.Item, second.Item, other.Item)
	}
}
