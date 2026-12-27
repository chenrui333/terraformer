// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestPanosV2ZoneDiscovery(t *testing.T) {
	setPanosPlugin(t, "2.0.15")
	p := PanosProvider{V2: true}
	for _, scope := range []string{"branch", "shared"} {
		if err := p.Init([]string{"device_group", scope}); err != nil {
			t.Fatal(err)
		}
		if _, ok := p.GetSupportedService()["zones"]; ok || p.InitService("zones", false) == nil {
			t.Fatalf("Panorama %s treated as a zone location", scope)
		}
		if err := p.InitService("addresses", false); err != nil {
			t.Fatal(err)
		}
		if err := p.GetService().ParseFilters([]string{"Type=zone;Name=name;Value=dmz"}); err == nil {
			t.Fatal("Panorama wildcard silently ignored a zone filter")
		}
	}
	if err := p.Init([]string{"vsys", "vsys2"}); err != nil {
		t.Fatal(err)
	}
	const path = "/config/devices/entry[@name='localhost.localdomain']/vsys/entry[@name='vsys2']/zone/entry"
	usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.FormValue("type") {
		case "op":
			fmt.Fprint(w, `<response status="success"><result><system><model>PA-VM</model><sw-version>11.1.0</sw-version></system></result></response>`)
		case "config":
			if r.FormValue("xpath") != path || r.FormValue("action") != "get" {
				t.Errorf("unexpected zone discovery %q", r.FormValue("xpath"))
			}
			fmt.Fprint(w, `<response status="success"><result><zone><entry name="trust"/><entry name="untrust"/><entry name="dmz"/></zone></result></response>`)
		default:
			t.Error("unexpected device operation")
		}
	})))
	id := func(name string) string {
		return base64.StdEncoding.EncodeToString([]byte(`{"location":{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}},"name":"` + name + `"}`))
	}
	for _, tc := range []struct {
		filters []string
		want    string
	}{
		{nil, "dmz"},
		{[]string{"Name=name;Value=dmz:trust"}, "dmz"},
		{[]string{"Type=zone;Name=name;Value=trust"}, "trust"},
		{[]string{"panos_zone=" + id("untrust")}, "untrust"},
	} {
		if err := p.InitService("zones", false); err != nil {
			t.Fatal(err)
		}
		g := p.GetService()
		if err := g.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		skips := &importreport.Skips{}
		g.CollectSkips(skips)
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		if got := skips.All(); tc.filters == nil && !slices.Equal(got, []importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "panos_zone", Objects: 2}}) {
			t.Errorf("counted %v", got)
		}
		g.InitialCleanup()
		rows := g.GetResources()
		if len(rows) != 1 || rows[0].InstanceInfo.Type != "panos_zone" || rows[0].InstanceState.ID != id(tc.want) {
			t.Fatalf("filters %v: expected only %q, got %v", tc.filters, tc.want, rows)
		}
		if err := p.ValidateImportPlan(map[string][]terraformutils.Resource{"zones": rows}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPanosV2ZoneNetworkMode(t *testing.T) {
	setPanosPlugin(t, "2.0.15")
	p := PanosProvider{V2: true}
	if err := p.Init([]string{"vsys", "vsys2"}); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService("zones", false); err != nil {
		t.Fatal(err)
	}
	g := p.GetService()
	const identity = `"location":{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}},"name":"dmz"`
	id := base64.StdEncoding.EncodeToString([]byte(`{` + identity + `}`))
	for _, tc := range []struct {
		network string
		want    map[string]any
	}{
		{`{"layer3":[],"tap":null,"net_inspection":false}`, map[string]any{"layer3": []any{}, "net_inspection": false}},
		{`{"tap":["ethernet1/1"],"log_setting":"${literal}"}`, map[string]any{"tap": []any{"ethernet1/1"}, "log_setting": "$${literal}"}},
		{`{"tunnel":{},"layer3":null}`, map[string]any{"tunnel": map[string]any{}}},
		{`{"virtual_wire":["ethernet1/3","ethernet1/2"]}`, map[string]any{"virtual_wire": []any{"ethernet1/3", "ethernet1/2"}}},
		{`{"tap":[],"tunnel":{}}`, nil},
		{`{"layer2":null,"log_setting":"log"}`, nil},
		{`null`, nil},
	} {
		r := terraformutils.NewSimpleResource(id, "dmz", "panos_zone", "panos", nil)
		r.InstanceState.TypedAttributes = json.RawMessage(`{` + identity + `,"device_acl":{"exclude_list":null,"include_list":[]},"user_acl":{},"network":` + tc.network + `}`)
		r.Item = map[string]any{"name": "dmz"}
		g.SetResources([]terraformutils.Resource{r})
		err := g.PostConvertHook()
		if tc.want == nil {
			if err == nil {
				t.Errorf("accepted invalid zone mode %s", tc.network)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		item := g.GetResources()[0].Item
		if !reflect.DeepEqual(item["network"], tc.want) || !reflect.DeepEqual(item["device_acl"], map[string]any{"include_list": []any{}}) || !reflect.DeepEqual(item["user_acl"], map[string]any{}) {
			t.Errorf("zone shape changed for %s: %v", tc.network, item)
		}
	}
}
