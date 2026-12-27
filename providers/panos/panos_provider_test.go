// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/vsys"
	"github.com/chenrui333/terraformer/terraformutils"
)

type panosUnsupportedResourcesFile struct {
	Version   int                                `json:"version"`
	Resources []panosUnsupportedResourceMetadata `json:"resources"`
}

type panosUnsupportedResourceMetadata struct {
	Resource   string   `json:"resource"`
	Status     string   `json:"status"`
	References []string `json:"references"`
}

func TestPanosProviderInitRequiresArgs(t *testing.T) {
	provider := PanosProvider{vsys: "old-vsys"}

	err := provider.Init(nil)
	if err == nil {
		t.Fatal("expected missing args error")
	}
	if !strings.Contains(err.Error(), "vsys is required") {
		t.Fatalf("Init error = %q, want missing PAN-OS args", err)
	}
	if provider.vsys != "" {
		t.Fatalf("vsys = %q, want empty after failed init", provider.vsys)
	}
}

func TestPanosProviderInitStoresArgs(t *testing.T) {
	setPanosPlugin(t, "1.8.3")
	var provider PanosProvider

	if err := provider.Init([]string{"vsys1"}); err != nil {
		t.Fatalf("expected Init to succeed: %v", err)
	}
	if provider.vsys != "vsys1" {
		t.Fatalf("vsys = %q, want vsys1", provider.vsys)
	}
}

func setPanosPlugin(t *testing.T, version string) {
	t.Helper()
	dataDir := t.TempDir()
	t.Chdir(t.TempDir())
	t.Setenv("TF_DATA_DIR", dataDir)
	t.Setenv("HOME", dataDir)
	t.Setenv("USERPROFILE", dataDir)
	if version == "" {
		return
	}
	dir := filepath.Join(dataDir, "providers", "registry.terraform.io", "paloaltonetworks", "panos", version, runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terraform-provider-panos_v"+version), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPanosIncompatiblePlugin(t *testing.T) {
	for _, version := range []string{"", "dev", "1.8", "1.8.2", "1.11.1-rc1", "2.0.15"} {
		t.Run("version="+version, func(t *testing.T) {
			setPanosPlugin(t, version)
			t.Setenv("PANOS_HOSTNAME", "")
			provider := PanosProvider{vsys: "old"}
			_, discoveryErr := Initialize()
			for stage, err := range map[string]error{
				"discovery": discoveryErr,
				"plan":      provider.Init([]string{"vsys2"}),
			} {
				if err == nil || !strings.Contains(err.Error(), "PaloAltoNetworks/panos") ||
					!strings.Contains(err.Error(), ">= 1.8.3, < 2.0.0") || !strings.Contains(err.Error(), "terraform init") ||
					!strings.Contains(err.Error(), version) {
					t.Errorf("%s: expected actionable plugin error, got %v", stage, err)
				}
			}
			if provider.vsys != "" {
				t.Fatalf("failed init left vsys %q", provider.vsys)
			}
		})
	}
}

func TestPanosWildcardSelection(t *testing.T) {
	for _, tc := range []struct {
		client interface{}
		want   []string
	}{
		{&pango.Firewall{}, []string{"firewall_device_config", "firewall_networking", "firewall_objects", "firewall_policy"}},
		{&pango.Panorama{}, []string{"panorama_device_config", "panorama_networking", "panorama_objects", "panorama_plugins", "panorama_policy"}},
	} {
		for _, requested := range [][]string{{"*"}, {"panorama_policy", "*", "firewall_objects", "*"}} {
			got := FilterCallableResources(tc.client, requested)
			if !slices.Equal(got, tc.want) {
				t.Errorf("%T with %v selected %v, want %v", tc.client, requested, got, tc.want)
			}
		}
	}
}

func usePanosAPIServer(t *testing.T, server *httptest.Server) {
	t.Helper()
	t.Cleanup(server.Close)
	for _, key := range []string{"USERNAME", "PASSWORD", "TIMEOUT", "TARGET", "HEADERS", "VERIFY_CERTIFICATE", "LOGGING"} {
		t.Setenv("PANOS_"+key, "")
	}
	t.Setenv("PANOS_HOSTNAME", "127.0.0.1")
	t.Setenv("PANOS_PORT", strconv.Itoa(server.Listener.Addr().(*net.TCPAddr).Port))
	t.Setenv("PANOS_PROTOCOL", "http")
	t.Setenv("PANOS_API_KEY", "test")
}

func TestPanosV1AddressDiscovery(t *testing.T) {
	for _, tc := range []struct {
		model, scope, vsys, service string
	}{
		{"PA-VM", "vsys2", "vsys2", "firewall_objects"},
		{"Panorama", "branch", "shared", "panorama_objects"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			setPanosPlugin(t, "1.11.1")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.FormValue("type") {
				case "op":
					fmt.Fprintf(w, `<response status="success"><result><system><model>%s</model><sw-version>8.1.0</sw-version></system></result></response>`, tc.model)
				case "config":
					path := r.FormValue("xpath")
					if strings.HasSuffix(path, "/vsys/entry/@name") {
						fmt.Fprint(w, `<response status="success"><result><entry name="vsys2"/></result></response>`)
						return
					}
					if !strings.Contains(path, tc.scope) || !strings.HasSuffix(path, "/address/entry/@name") {
						t.Errorf("unexpected address lookup %q", path)
					}
					fmt.Fprint(w, `<response status="success"><result><entry name="Web-01"/></result></response>`)
				default:
					t.Errorf("unexpected PAN-OS request type %q", r.FormValue("type"))
				}
			}))
			usePanosAPIServer(t, server)
			client, err := Initialize()
			if err != nil {
				t.Fatal(err)
			}
			vsys, discovered, err := SelectVsys(nil)
			if err != nil || !slices.Equal(vsys, []string{tc.vsys}) {
				t.Fatalf("SelectVsys = %v, %v; want %s", vsys, err, tc.vsys)
			}
			for mode, c := range map[string]interface{}{"explicit": client, "automatic": discovered} {
				services := FilterCallableResources(c, []string{"firewall_objects", "panorama_objects"})
				if !slices.Equal(services, []string{tc.service}) {
					t.Fatalf("%s VSYS selected %v, want %s", mode, services, tc.service)
				}
			}

			service := PanosService{client: client, vsys: tc.vsys}
			var resources []terraformutils.Resource
			if tc.model == "Panorama" {
				resources = (&PanoramaObjectsGenerator{service}).createAddressObjectResources(tc.scope)
			} else {
				resources = (&FirewallObjectsGenerator{service}).createAddressObjectResources()
			}
			if len(resources) != 1 {
				t.Fatalf("got %d addresses, want 1", len(resources))
			}
			r := resources[0]
			if r.InstanceInfo.Type != "panos_address_object" || r.InstanceState.ID != tc.scope+":Web-01" {
				t.Fatalf("unexpected v1 address: %s %q", r.InstanceInfo.Type, r.InstanceState.ID)
			}
		})
	}
}

func TestPanosBGPAuthProfileResourcesAreSkipped(t *testing.T) {
	for _, model := range []string{"PA-VM", "Panorama"} {
		t.Run(model, func(t *testing.T) {
			setPanosPlugin(t, "1.11.1")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch path := r.FormValue("xpath"); {
				case r.FormValue("type") == "op":
					fmt.Fprintf(w, `<response status="success"><result><system><model>%s</model><sw-version>8.1.0</sw-version></system></result></response>`, model)
				case strings.HasSuffix(path, "/virtual-router/entry/@name"):
					fmt.Fprint(w, `<response status="success"><result><entry name="virtual-router"/></result></response>`)
				case strings.Contains(path, "auth-profile"):
					t.Error("attempted to discover secret-bearing BGP profiles")
					fmt.Fprint(w, `<response status="success"><result><entry name="masked"/></result></response>`)
				default:
					fmt.Fprint(w, `<response status="success"><result></result></response>`)
				}
			}))
			usePanosAPIServer(t, server)
			client, err := Initialize()
			if err != nil {
				t.Fatal(err)
			}
			service := PanosService{client: client, vsys: "vsys1"}
			var resources []terraformutils.Resource
			if model == "Panorama" {
				entries := []vsys.Entry{
					{Name: "unassigned"},
					{Name: "vsys1", NetworkImports: &vsys.NetworkImports{VirtualRouters: []string{"virtual-router"}}},
				}
				resources = (&PanoramaNetworkingGenerator{service}).createVirtualRouterResources("template", "", entries)
			} else {
				resources = (&FirewallNetworkingGenerator{service}).createVirtualRouterResources()
			}
			var found bool
			for _, r := range resources {
				switch r.InstanceInfo.Type {
				case "panos_bgp_auth_profile", "panos_panorama_bgp_auth_profile":
					t.Fatal("generated a masked authentication profile")
				case "panos_virtual_router", "panos_panorama_virtual_router":
					found = true
				}
			}
			if !found {
				t.Fatal("virtual router discovery did not run")
			}
		})
	}
}

func TestPanosUnsupportedResourcesMetadata(t *testing.T) {
	data, err := os.ReadFile("unsupported_resources.json")
	if err != nil {
		t.Fatalf("read unsupported resources: %v", err)
	}

	var metadata panosUnsupportedResourcesFile
	if err := json.Unmarshal(data, &metadata); err != nil {
		t.Fatalf("decode unsupported resources: %v", err)
	}
	if metadata.Version != 1 {
		t.Fatalf("unsupported resources version = %d, want 1", metadata.Version)
	}

	entries := map[string]panosUnsupportedResourceMetadata{}
	for _, resource := range metadata.Resources {
		entries[resource.Resource] = resource
	}

	for _, resourceName := range []string{"panos_bgp_auth_profile", "panos_panorama_bgp_auth_profile"} {
		resource, ok := entries[resourceName]
		if !ok {
			t.Fatalf("unsupported metadata is missing %s", resourceName)
		}
		if resource.Status != "secret-required" {
			t.Fatalf("%s status = %q, want secret-required", resourceName, resource.Status)
		}
		if len(resource.References) == 0 {
			t.Fatalf("%s metadata is missing references", resourceName)
		}
	}
}

// The provider replaces an object whose router name changes.
func TestNetworkingKeepsRouterNames(t *testing.T) {
	firewall, panorama := &FirewallNetworkingGenerator{}, &PanoramaNetworkingGenerator{}
	for prefix, service := range map[string]terraformutils.ServiceGenerator{"panos_": firewall, "panos_panorama_": panorama} {
		var resources []terraformutils.Resource
		for _, name := range []string{"virtual_router", "bgp", "static_route_ipv4", "bgp_aggregate", "bgp_aggregate_suppress_filter", "bgp_peer", "bgp_conditional_adv_advertise_filter"} {
			r := terraformutils.NewSimpleResource(name, name, prefix+name, "panos", nil)
			r.Item = map[string]any{"virtual_router": "edge", "bgp_aggregate": "summary", "peer_as": "65001"}
			resources = append(resources, r)
		}
		service.SetResources(resources)
		if err := service.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		for _, r := range service.GetResources() {
			if r.Item["virtual_router"] != "edge" || r.Item["bgp_aggregate"] != "summary" || r.Item["peer_as"] != "65001" {
				t.Errorf("%s: names became references: %v", r.InstanceInfo.Type, r.Item)
			}
		}
	}
}
