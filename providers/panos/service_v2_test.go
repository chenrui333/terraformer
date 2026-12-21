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
)

func TestPanosV2ServiceObjects(t *testing.T) {
	const devices = "/config/devices/entry[@name='localhost.localdomain']/"
	for _, tc := range []struct {
		service, kind, model, scope, target, path, location string
		entries, state, changed                             string
	}{
		{
			"services", "panos_service", "PA-VM", "vsys", "vsys2", devices + "vsys/entry[@name='vsys2']/service/entry",
			`{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}}`,
			`<entry name="Web"><protocol><udp><port>53</port><override><yes><timeout>120</timeout></yes></override></udp></protocol></entry>
			<entry name="service-http"><protocol><tcp><port>80</port></tcp></protocol></entry>
			<entry name="Mixed"><protocol><tcp><port>1</port></tcp><udp><port>2</port></udp></protocol></entry>
			<entry name="Missing"><protocol><tcp><source-port>80</source-port></tcp></protocol></entry>
			<entry name="Other"><protocol><tcp><port>80</port></tcp><sctp/></protocol></entry>
			<entry name="Default"><protocol><udp><port>53</port><override><yes/></override></udp></protocol></entry>
			<entry name="Override"><protocol><tcp><port>80</port></tcp></protocol><disable-override>yes</disable-override></entry>`,
			`"protocol":{"tcp":null,"udp":{"destination_port":"53","override":{"timeout":120}}},"tags":["Z","A"]`,
			`"protocol":{"tcp":{"destination_port":"80"},"udp":{"destination_port":"53"}}`,
		},
		{
			"service_groups", "panos_service_group", "Panorama", "device_group", "branch", devices + "device-group/entry[@name='branch']/service-group/entry",
			`{"device_group":{"name":"branch","panorama_device":"localhost.localdomain"}}`,
			`<service-group><entry name="Web"><members><member>Original</member></members></entry>
			<entry name="Blank"><members><member>OK</member><member> </member></members></entry>
			<entry name="Empty"><members/></entry>
			<entry name="Override"><members><member>OK</member></members><disable-override>yes</disable-override></entry></service-group>`,
			`"members":["Nested","A","service-https"],"tags":["Z","A"]`, `"members":[]`,
		},
		{
			"application_groups", "panos_application_group", "Panorama", "device_group", "branch", devices + "device-group/entry[@name='branch']/application-group/entry",
			`{"device_group":{"name":"branch","panorama_device":"localhost.localdomain"}}`,
			`<application-group>
			<entry name="Web" loc="branch"><members><member>ssl</member></members><disable-override>yes</disable-override></entry>
			<entry name="Parent" loc="shared"><members><member>dns</member></members></entry>
			<entry name="Override"><members><member>ssl</member></members><disable-override>invalid</disable-override></entry>
			<entry name="Empty"><members/></entry>
			<entry name="Blank"><members><member>ssl</member><member> </member></members></entry>
			</application-group>`,
			`"members":["Nested","web-browsing","ssl"],"disable_override":"yes"`, `"members":["ssl"],"disable_override":"invalid"`,
		},
		{
			"tags", "panos_administrative_tag", "Panorama", "device_group", "shared", "/config/shared/tag/entry",
			`{"shared":{}}`,
			`<tag><entry name="Web"><color>color17</color></entry>
			<entry name="Reserved"><color>color18</color></entry>
			<entry name="Invalid"><color>color43</color></entry>
			<entry name="Override"><disable-override>yes</disable-override></entry></tag>`,
			`"color":"color19"`, `"color":"color18"`,
		},
	} {
		t.Run(tc.service, func(t *testing.T) {
			setPanosPlugin(t, "2.0.15")
			usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("type") == "op" {
					fmt.Fprintf(w, `<response status="success"><result><system><model>%s</model><sw-version>11.1.0</sw-version></system></result></response>`, tc.model)
					return
				}
				if r.FormValue("action") != "get" || r.FormValue("xpath") != tc.path {
					t.Errorf("unexpected %s discovery: %s", tc.service, r.FormValue("xpath"))
				}
				fmt.Fprintf(w, `<response status="success"><result>%s</result></response>`, tc.entries)
			})))
			p := PanosProvider{V2: true}
			if err := p.Init([]string{tc.scope, tc.target}); err != nil {
				t.Fatal(err)
			}
			if err := p.InitService(tc.service, false); err != nil {
				t.Fatal(err)
			}
			g := p.GetService()
			for _, filter := range []string{tc.kind + "=vsys2:Web", "service_object=Web", tc.kind + "=" + base64.StdEncoding.EncodeToString([]byte(`{"location":{"vsys":{"name":"other"}},"name":"Web"}`))} {
				if err := g.ParseFilters([]string{filter}); err == nil {
					t.Errorf("accepted a v1 or cross-scope filter: %s", filter)
				}
			}
			prefix := `{"name":"Web","location":` + tc.location
			if err := g.ParseFilters([]string{tc.kind + "=" + base64.StdEncoding.EncodeToString([]byte(prefix+`}`))}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			if rows := g.GetResources(); len(rows) != 1 {
				t.Fatalf("expected only Web before ID filtering, got %v", rows)
			}
			g.InitialCleanup()
			rows := g.GetResources()
			id := base64.StdEncoding.EncodeToString([]byte(`{"location":` + tc.location + `,"name":"Web"}`))
			if len(rows) != 1 || rows[0].InstanceState.ID != id || rows[0].InstanceInfo.Type != tc.kind {
				t.Fatalf("wrong scoped identity: %v", rows)
			}
			if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{tc.service: rows}); err != nil {
				t.Fatal(err)
			}
			r := &rows[0]
			r.Item = map[string]any{"name": "Web"}
			r.InstanceState.TypedAttributes = json.RawMessage(prefix + `,` + tc.state + `}`)
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			if tc.service == "services" || tc.service == "service_groups" {
				if tags, ok := r.Item["tags"].([]string); !ok || !slices.Equal(tags, []string{"Z", "A"}) {
					t.Fatalf("lost tag order: %v", r.Item)
				}
			}
			switch tc.service {
			case "application_groups":
				members, err := json.Marshal(r.Item["members"])
				if err != nil || string(members) != `["Nested","web-browsing","ssl"]` || r.Item["disable_override"] != "yes" {
					t.Fatalf("lost application order or override: %v (%v)", r.Item, err)
				}
			case "service_groups":
				if members, ok := r.Item["members"].([]string); !ok || !slices.Equal(members, []string{"Nested", "A", "service-https"}) {
					t.Fatalf("lost member order or used stale discovery: %v", r.Item)
				}
			case "services":
				r.ObjectArguments = []string{"location", "protocol"}
				out, err := terraformutils.HclPrintResource(rows, nil, "hcl", true)
				if err != nil || !strings.Contains(string(out), `"53"`) || !strings.Contains(string(out), "120") || strings.Contains(string(out), "tcp") {
					t.Fatalf("incorrect UDP config: %s (%v)", out, err)
				}
			}
			r.InstanceState.TypedAttributes = json.RawMessage(prefix + `,` + tc.changed + `}`)
			if err := g.PostConvertHook(); err == nil {
				t.Fatal("accepted an unsupported variant after refresh")
			}
			r.InstanceState.ID = "vsys2:Web"
			if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{tc.service: rows}); err == nil {
				t.Fatal("accepted a v1 ID on the v2 adapter")
			}
		})
	}
}
