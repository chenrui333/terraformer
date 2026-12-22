// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

func TestPanosV2RequiresExplicitVersionAndLocation(t *testing.T) {
	for _, version := range []string{"", "1.11.1", "2.0.14", "2.0.15-rc1", "3.0.0"} {
		t.Run(version, func(t *testing.T) {
			setPanosPlugin(t, version)
			p := PanosProvider{V2: true}
			if err := p.Init([]string{"vsys", "vsys1"}); err == nil || !strings.Contains(err.Error(), "2.0.15") {
				t.Fatalf("wrong plugin accepted or no version guidance: %v", err)
			}
		})
	}
	setPanosPlugin(t, "2.0.15")
	p := PanosProvider{V2: true}
	for _, args := range [][]string{nil, {"vsys1"}, {"vsys", ""}, {"vsys", "shared"}, {"folder", "foo"}, {"ngfw", "fw"}, {"device_group", "can't"}} {
		if err := p.Init(args); err == nil {
			t.Errorf("accepted ambiguous scope %q", args)
		}
	}
	if err := p.InitService("firewall_objects", false); err == nil {
		t.Fatal("v2 selected legacy objects")
	}
	if err := p.ValidateImportPlan(nil); err == nil {
		t.Fatal("v2 accepted a saved plan")
	}
}

func TestPanosV2EndpointOwnership(t *testing.T) {
	t.Setenv("PANOS_HOSTNAME", "firewall.example.test")
	t.Setenv("PANOS_PORT", "")
	t.Setenv("PANOS_PROTOCOL", "")
	p := PanosProvider{V2: true, location: objectLocation{kind: "vsys", name: "vsys1"}}
	owner := p.DiscoveryArgs()[0]
	t.Setenv("PANOS_PROTOCOL", "https")
	if p.DiscoveryArgs()[0] != owner {
		t.Fatal("explicit default HTTPS changed the import scope")
	}
	t.Setenv("PANOS_PROTOCOL", "http")
	if p.DiscoveryArgs()[0] == owner {
		t.Fatal("port 80 inventory could replace port 443 inventory")
	}
}

func TestPanosV2DeniedDiscovery(t *testing.T) {
	for _, body := range []string{`{"error":"denied"}`, `<response status="error" code="16"/>`, `<response status="success"/>`} {
		t.Run(body, func(t *testing.T) {
			usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("type") == "op" {
					fmt.Fprint(w, `<response status="success"><result><system><model>PA-VM</model><sw-version>11.1.0</sw-version></system></result></response>`)
					return
				}
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, body)
			})))
			g := objectGenerator{location: objectLocation{kind: "vsys", name: "vsys1"}}
			g.SetName("addresses")
			if err := g.InitResources(); err == nil {
				t.Error("denial treated as successful empty discovery")
			}
		})
	}
}

func TestPanosV2StaticAddressGroups(t *testing.T) {
	const devices = "/config/devices/entry[@name='localhost.localdomain']/"
	labels := map[string]bool{}
	for _, tc := range []struct {
		model, kind, scope, path, location string
	}{
		{"PA-VM", "vsys", "vsys2", devices + "vsys/entry[@name='vsys2']", `{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}}`},
		{"Panorama", "device_group", "branch", devices + "device-group/entry[@name='branch']", `{"device_group":{"name":"branch","panorama_device":"localhost.localdomain"}}`},
		{"Panorama", "device_group", "shared", "/config/shared", `{"shared":{}}`},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			setPanosPlugin(t, "2.0.15")
			usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("type") == "op" {
					fmt.Fprintf(w, `<response status="success"><result><system><model>%s</model><sw-version>11.1.0</sw-version></system></result></response>`, tc.model)
					return
				}
				if path := r.FormValue("xpath"); path != tc.path+"/address-group/entry" || r.FormValue("action") != "get" {
					t.Errorf("unexpected group discovery %q", path)
				}
				entries := `<entry name="Web-01"><static><member>A</member></static></entry>
					<entry name="Web_01"><static><member>B</member></static><disable-override>no</disable-override></entry>
					<entry name="Dynamic"><dynamic><filter>blue</filter></dynamic></entry>
					<entry name="Empty"><static/></entry>
					<entry name="Mixed"><static><member>X</member></static><dynamic/></entry>
					<entry name="Override"><static><member>X</member></static><disable-override>yes</disable-override></entry>`
				if tc.scope == "shared" {
					entries = "<address-group>" + entries + "</address-group>"
				}
				fmt.Fprintf(w, `<response status="success"><result>%s</result></response>`, entries)
			})))
			p := PanosProvider{V2: true}
			if err := p.Init([]string{tc.kind, tc.scope}); err != nil {
				t.Fatal(err)
			}
			if err := p.InitService("address_groups", false); err != nil {
				t.Fatal(err)
			}
			g := p.GetService()
			if err := g.ParseFilters([]string{"address_group=vsys2:Web-01"}); err == nil {
				t.Fatal("accepted v1 group ID")
			}
			id := base64.StdEncoding.EncodeToString([]byte(`{"location":` + tc.location + `,"name":"Web-01"}`))
			if err := g.ParseFilters([]string{"panos_address_group=" + id, "Type=address;Name=name;Value=A"}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			if rows := g.GetResources(); len(rows) != 2 {
				t.Fatalf("expected both static groups before ID cleanup, got %v", rows)
			}
			for _, row := range g.GetResources() {
				if labels[row.ResourceName] {
					t.Fatalf("group label collision %q", row.ResourceName)
				}
				labels[row.ResourceName] = true
			}
			g.InitialCleanup()
			rows := g.GetResources()
			if len(rows) != 1 || rows[0].InstanceInfo.Type != "panos_address_group" || rows[0].InstanceState.ID != id {
				t.Fatalf("expected one location-specific group, got %v", rows)
			}
			if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{"address_groups": rows}); err != nil {
				t.Fatal(err)
			}
			if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{"addresses": rows}); err == nil {
				t.Fatal("accepted group under addresses")
			}
			r := &rows[0]
			r.Item = map[string]any{"name": "Web-01"}
			prefix := `{"name":"Web-01","location":` + tc.location + `,`
			r.InstanceState.TypedAttributes = json.RawMessage(prefix + `"static":["Nested","A"],"dynamic":null}`)
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			if members, ok := r.Item["static"].([]any); !ok || !slices.Equal(members, []any{"Nested", "A"}) {
				t.Fatalf("lost refreshed membership: %v", r.Item)
			}
			if location, err := json.Marshal(r.Item["location"]); err != nil || string(location) != tc.location {
				t.Fatalf("wrong group location: %s (%v)", location, err)
			}
			for _, fields := range []string{`"static":[]`, `"dynamic":{"filter":"tag"}`, `"static":["A"],"dynamic":{}`, `"static":["A"],"disable_override":"yes"`} {
				r.InstanceState.TypedAttributes = json.RawMessage(prefix + fields + `}`)
				if err := g.PostConvertHook(); err == nil {
					t.Errorf("accepted incompatible group after refresh: %s", fields)
				}
			}
		})
	}
}

func TestPanosV2TypedFiltersSkipSiblingDiscovery(t *testing.T) {
	usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("unexpected device call for unselected service")
	})))
	p := PanosProvider{V2: true, location: objectLocation{kind: "vsys", name: "vsys1"}}
	for service, sibling := range map[string]string{
		"addresses": "panos_address_group", "address_groups": "address",
		"services": "panos_service_group", "service_groups": "administrative_tag", "tags": "service",
		"zones": "application_group", "application_groups": "panos_service_group",
	} {
		if err := p.InitService(service, false); err != nil {
			t.Fatal(err)
		}
		g := p.GetService()
		if err := g.ParseFilters([]string{"Type=" + sibling + ";Name=name;Value=Web", "Name=description;Value=test"}); err != nil {
			t.Fatal(err)
		}
		if err := g.InitResources(); err != nil || len(g.GetResources()) != 0 {
			t.Errorf("%s loaded despite sibling filter: %v", service, err)
		}
	}
}

func TestPanosV2AddressDiscovery(t *testing.T) {
	const devices = "/config/devices/entry[@name='localhost.localdomain']/"
	labels := map[string]bool{}
	for _, tc := range []struct {
		model, kind, scope, path, location string
	}{
		{"PA-VM", "vsys", "vsys2", devices + "vsys/entry[@name='vsys2']", `{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}}`},
		{"Panorama", "device_group", "branch", devices + "device-group/entry[@name='branch']", `{"device_group":{"name":"branch","panorama_device":"localhost.localdomain"}}`},
		{"Panorama", "device_group", "shared", "/config/shared", `{"shared":{}}`},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			setPanosPlugin(t, "2.0.15")
			usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.FormValue("type") {
				case "op":
					fmt.Fprintf(w, `<response status="success"><result><system><model>%s</model><sw-version>11.1.0</sw-version></system></result></response>`, tc.model)
				case "config":
					if path := r.FormValue("xpath"); path != tc.path+"/address/entry/@name" || r.FormValue("action") != "get" {
						t.Errorf("unexpected address discovery %q", path)
					}
					fmt.Fprint(w, `<response status="success"><result><entry name="Web-01"/><entry name="Web_01"/></result></response>`)
				default:
					t.Error("unexpected device operation")
				}
			})))
			p := PanosProvider{V2: true}
			if err := p.Init([]string{tc.kind, tc.scope}); err != nil {
				t.Fatal(err)
			}
			if err := p.InitService("addresses", false); err != nil {
				t.Fatal(err)
			}
			g := p.GetService()
			if err := g.ParseFilters([]string{"address=vsys2:Web-01"}); err == nil {
				t.Fatal("accepted a v1 address ID")
			}
			id := base64.StdEncoding.EncodeToString([]byte(`{"location":` + tc.location + `,"name":"Web-01"}`))
			if err := g.ParseFilters([]string{"panos_address=" + id}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			for _, r := range g.GetResources() {
				if labels[r.ResourceName] {
					t.Fatalf("address label collision %q", r.ResourceName)
				}
				labels[r.ResourceName] = true
			}
			g.InitialCleanup()
			rows := g.GetResources()
			if len(rows) != 1 || rows[0].InstanceState.ID != id || rows[0].InstanceInfo.Type != "panos_address" {
				t.Fatalf("expected one location-specific address, got %v", rows)
			}
			if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{"addresses": rows}); err != nil {
				t.Fatalf("rejected fresh v2 import: %v", err)
			}
			if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{"firewall_objects": rows}); err == nil {
				t.Fatal("v2 accepted v1 service")
			}
			r := &rows[0]
			if r.InstanceState.Meta[tfcompat.MetaKeyImportBeforeRead] != true || r.InstanceState.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh] != true {
				t.Fatal("idless provider requires import before read and retained filter identity")
			}
			r.Item = map[string]any{"name": "Web-01", "fqdn": "web.example.test"}
			r.InstanceState.TypedAttributes = json.RawMessage(`{"name":"Web-01","location":` + tc.location + `}`)
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			if location, err := json.Marshal(r.Item["location"]); err != nil || string(location) != tc.location {
				t.Fatalf("lost refreshed location: %s (%v)", location, err)
			}
			r.Item["ip_netmask"] = "192.0.2.1/32"
			if err := g.PostConvertHook(); err == nil {
				t.Error("accepted conflicting address values")
			}
			delete(r.Item, "ip_netmask")
			r.InstanceState.TypedAttributes = json.RawMessage(`{"name":"Web-01","location":{"vsys":{"name":"vsys3"}}}`)
			if err := g.PostConvertHook(); err == nil {
				t.Error("accepted a different location after refresh")
			}

			// Only identities known to match should ever reach provider refresh.
			g.SetResources(nil)
			if err := g.ParseFilters([]string{"Type=address;Name=name;Value=Web_01", "Name=fqdn;Value=web.example.test"}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			want := base64.StdEncoding.EncodeToString([]byte(`{"location":` + tc.location + `,"name":"Web_01"}`))
			if got := g.GetResources(); len(got) != 1 || got[0].InstanceState.ID != want {
				t.Fatalf("name filter scheduled the wrong reads: %v", got)
			}
		})
	}
}
