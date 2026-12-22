// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

const (
	testTemplate = testDevice + "/template/entry[@name='edge']" + testDevice
	testRouters  = testDevice + "/network/virtual-router/entry"
)

func objectID(t *testing.T, r terraformutils.Resource) string {
	t.Helper()
	id, err := base64.StdEncoding.DecodeString(r.InstanceState.ID)
	if err != nil {
		t.Fatal(err)
	}
	return string(id)
}

func TestPanosV2LocationScopes(t *testing.T) {
	setPanosPlugin(t, "2.0.15")
	for _, tc := range []struct{ kind, name, has, not string }{
		{"vsys", "vsys2", "antivirus_profiles", "vulnerability_profiles"},
		{"device_group", "branch", "log_forwarding_profiles", "zones"},
		{"ngfw", localDevice, "ethernet_interfaces", "addresses"},
		{"template", "edge", "virtual_routers", "zones"},
		{"template_stack", "edge", "static_routes_ipv4", "tags"},
	} {
		p := PanosProvider{V2: true}
		if err := p.Init([]string{tc.kind, tc.name}); err != nil {
			t.Fatal(err)
		}
		services := p.GetSupportedService()
		if services[tc.has] == nil || services[tc.not] != nil {
			t.Errorf("%s: wrong services", tc.kind)
		}
		if CheckLocation(tc.has, tc.kind) != nil || CheckLocation(tc.not, tc.kind) == nil {
			t.Errorf("%s: wrong location check", tc.kind)
		}
		if err := p.InitService(tc.has, false); err != nil {
			t.Fatal(err)
		}
		if err := p.GetService().ParseFilters([]string{"Type=" + strings.TrimPrefix(v2Objects[tc.not].kind, "panos_") + ";Name=name;Value=x"}); err == nil {
			t.Errorf("%s: ignored a filter for another location", tc.kind)
		}
	}
	for model, location := range map[string]objectLocation{
		"PA-VM": {"template", "edge"}, "Panorama": {"ngfw", localDevice}, "M-600": {"vsys", "vsys1"}, "": {"ngfw", localDevice},
	} {
		if location.checkModel(model) == nil {
			t.Errorf("%q accepted a %s location", model, location.kind)
		}
	}
}

// An interface in a template belongs to the vsys that imports it. A missing or
// wrong vsys in the import ID makes the provider plan a replacement.
func TestPanosV2TemplateMembership(t *testing.T) {
	const systems = testTemplate + "/vsys/entry"
	replies := map[string]string{
		testTemplate + "/network/interface/loopback/units/entry": `<entry name="loopback.1"/><entry name="loopback.2"/>`,
		systems + "/@name": `<entry name="vsys1"/><entry name="vsys2"/>`,
		systems + "[@name='vsys1']/import/network/interface": notFoundReply,
		systems + "[@name='vsys2']/import/network/interface": `<interface><member>loopback.2</member></interface>`,
	}
	servePanosConfig(t, "Panorama", replies)
	g, err := discover(t, "template", "edge", "loopback_interfaces")
	if err != nil {
		t.Fatal(err)
	}
	rows := g.GetResources()
	if len(rows) != 2 || !strings.Contains(objectID(t, rows[0]), `"vsys":""`) || !strings.Contains(objectID(t, rows[1]), `"vsys":"vsys2"`) {
		t.Fatalf("wrong vsys membership: %v", rows)
	}
	g, err = discover(t, "template", "edge", "loopback_interfaces", "panos_loopback_interface="+rows[1].InstanceState.ID)
	if err != nil {
		t.Fatal(err)
	}
	if g.InitialCleanup(); len(g.GetResources()) != 1 {
		t.Fatal("rejected a template ID with its vsys")
	}
	wrong := base64.StdEncoding.EncodeToString([]byte(strings.Replace(objectID(t, rows[1]), "vsys2", "vsys1", 1)))
	if _, err := discover(t, "template", "edge", "loopback_interfaces", "panos_loopback_interface="+wrong); err == nil {
		t.Fatal("ignored an ID for another vsys")
	}
	for name, reply := range map[string]string{
		"denied":    `<response status="error" code="16"/>`,
		"ambiguous": `<interface><member>loopback.2</member></interface>`,
	} {
		replies[systems+"[@name='vsys1']/import/network/interface"] = reply
		if _, err := discover(t, "template", "edge", "loopback_interfaces"); err == nil {
			t.Errorf("%s membership accepted", name)
		}
	}
}

func TestPanosV2UnsafeConfiguration(t *testing.T) {
	const lists = testDevice + "/vsys/entry[@name='vsys2']/external-list/entry"
	const secret = "do-not-print"
	for _, tc := range []struct{ kind, scope, service, path, object string }{
		{"vsys", "vsys2", "external_dynamic_lists", lists, `<entry name="X"><type><ip><auth><username>u</username><password>` + secret + `</password></auth></ip></type></entry>`},
		{"vsys", "vsys2", "external_dynamic_lists", lists, `<entry name="X"><type><ip><url>https://u:` + secret + `@lists.example.test/</url></ip></type></entry>`},
		{"vsys", "vsys2", "external_dynamic_lists", lists, `<entry name="X"><type><ip><url>https://lists.example.test/?key=` + secret + `</url></ip></type></entry>`},
		{"vsys", "vsys2", "external_dynamic_lists", lists, `<entry name="X" loc="predefined"/>`},
		{"ngfw", localDevice, "ethernet_interfaces", testDevice + "/network/interface/ethernet/entry", `<entry name="X"><layer3><pppoe><password>` + secret + `</password></pppoe></layer3></entry>`},
		{"ngfw", localDevice, "ethernet_interfaces", testDevice + "/network/interface/ethernet/entry", `<entry name="X"><comment ptpl="edge" src="tpl">Pushed</comment></entry>`},
		{"ngfw", localDevice, "virtual_routers", testRouters, `<entry name="X"><protocol><ospf><auth-profile><entry name="A"><md5><entry name="1"><key>` + secret + `</key></entry></md5></entry></auth-profile></ospf></protocol></entry>`},
	} {
		servePanosConfig(t, "PA-VM", map[string]string{tc.path: tc.object})
		if g, err := discover(t, tc.kind, tc.scope, tc.service); err != nil || len(g.GetResources()) != 0 {
			t.Errorf("%s: expected a skipped object: %v", tc.object, err)
		}
		filter := "Type=" + strings.TrimPrefix(v2Objects[tc.service].kind, "panos_") + ";Name=name;Value=X"
		if _, err := discover(t, tc.kind, tc.scope, tc.service, filter); err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: expected an error without the credential, got %v", tc.object, err)
		}
	}
}

func TestPanosV2RoutersAndRoutes(t *testing.T) {
	const route = `<routing-table><ip><static-route><entry name="Default"/></static-route></ip></routing-table>`
	servePanosConfig(t, "PA-VM", map[string]string{testRouters: `<entry name="default"><protocol/></entry><entry name="A">` + route + `</entry><entry name="B">` + route + `</entry>`})
	g, err := discover(t, "ngfw", localDevice, "virtual_routers")
	if err != nil || len(g.GetResources()) != 2 {
		t.Fatalf("expected two routers without the factory default: %v", err)
	}
	if g, err = discover(t, "ngfw", localDevice, "virtual_routers", "Type=virtual_router;Name=name;Value=default"); err != nil || len(g.GetResources()) != 1 {
		t.Fatalf("explicit default router: %v", err)
	}
	g, err = discover(t, "ngfw", localDevice, "static_routes_ipv4")
	if err != nil {
		t.Fatal(err)
	}
	rows := g.GetResources()
	if len(rows) != 2 || rows[0].ResourceName == rows[1].ResourceName || !strings.Contains(objectID(t, rows[1]), `"virtual_router":"B"`) {
		t.Fatalf("routes with the same name are not distinct: %v", rows)
	}
	// A route belongs to the template that provides its router or its table.
	for _, pushed := range []string{
		`<entry name="C" ptpl="edge" src="tpl">` + route + `</entry>`,
		`<entry name="C">` + strings.Replace(route, "<ip>", `<ip src="tpl">`, 1) + `</entry>`,
	} {
		servePanosConfig(t, "PA-VM", map[string]string{testRouters: pushed + `<entry name="A">` + route + `</entry>`})
		if g, err = discover(t, "ngfw", localDevice, "static_routes_ipv4"); err != nil || len(g.GetResources()) != 1 || !strings.Contains(objectID(t, g.GetResources()[0]), `"virtual_router":"A"`) {
			t.Fatalf("imported a route from a template: %v", err)
		}
	}
	servePanosConfig(t, "PA-VM", map[string]string{testRouters: `<entry name="default">` + route + `</entry>`})
	if g, err = discover(t, "ngfw", localDevice, "virtual_routers"); err != nil || len(g.GetResources()) != 1 {
		t.Fatalf("default router with a route is user-owned: %v", err)
	}
}

func TestPanosV2ProviderDefaults(t *testing.T) {
	const location = `"location":{"ngfw":{"ngfw_device":"localhost.localdomain"},"template":null}`
	id := base64.StdEncoding.EncodeToString([]byte(`{"location":{"ngfw":{"ngfw_device":"localhost.localdomain"}},"name":"loopback.1"}`))
	row := func(fields string) terraformutils.Resource {
		r := terraformutils.NewSimpleResource(id, "loopback", "panos_loopback_interface", "panos", nil)
		r.InstanceState.Attributes = map[string]string{"name": "loopback.1"}
		r.InstanceState.TypedAttributes = json.RawMessage(`{"name":"loopback.1",` + location + `,` + fields + `}`)
		return r
	}
	named := []terraformutils.ResourceFilter{{ServiceName: "loopback_interface", FieldPath: "name", AcceptableValues: []string{"loopback.1"}}}
	for _, tc := range []struct {
		fields string
		filter []terraformutils.ResourceFilter
		rows   int
		fails  bool
	}{
		{`"mtu":1500,"ipv6":null,"ip":[{"name":"192.0.2.1/32"}],"comment":"${x}"`, nil, 1, false},
		{`"ipv6":{"interface_id":null,"enabled":true}`, nil, 0, false},
		{`"ipv6":{"interface_id":null,"enabled":true}`, named, 0, true},
		{`"password":"[PLAINTEXT-VALUE-MISSING]"`, nil, 0, true},
	} {
		g := objectGenerator{location: objectLocation{"ngfw", localDevice}}
		g.SetName("loopback_interfaces")
		g.Filter = tc.filter
		g.Resources = []terraformutils.Resource{row(tc.fields)}
		err := g.PostConvertHook()
		if (err != nil) != tc.fails || !tc.fails && len(g.Resources) != tc.rows {
			t.Errorf("%s: got %d rows, %v", tc.fields, len(g.Resources), err)
		}
		if tc.rows == 1 {
			want := map[string]any{
				"name": "loopback.1", "mtu": json.Number("1500"), "comment": "$${x}",
				"ip":       []any{map[string]any{"name": "192.0.2.1/32"}},
				"location": map[string]any{"ngfw": map[string]any{"ngfw_device": localDevice}},
			}
			if !reflect.DeepEqual(g.Resources[0].Item, want) {
				t.Errorf("wrong configuration: %v", g.Resources[0].Item)
			}
		}
	}
}

func TestNATRuleConfiguration(t *testing.T) {
	const match = `<nat-type>ipv4</nat-type><service>any</service><to-interface>any</to-interface><from><member>B</member><member>A</member></from><to><member>dmz</member></to><source><member>any</member></source><destination><member>any</member></destination>`
	for _, tc := range []struct{ body, want string }{
		{match, `{}`},
		{match + `<source-translation><dynamic-ip><translated-address><member>pool</member></translated-address><fallback><translated-address><member>spare</member></translated-address></fallback></dynamic-ip></source-translation>`,
			`{"source_translation":{"dynamic_ip":{"translated_address":["pool"],"fallback":{"translated_address":["spare"]}}}}`},
		{match + `<dynamic-destination-translation><translated-address>fqdn</translated-address><translated-port>443</translated-port><distribution>round-robin</distribution></dynamic-destination-translation>`,
			`{"dynamic_destination_translation":{"translated_address":"fqdn","translated_port":443,"distribution":"round-robin"}}`},
		{strings.Replace(match, "<nat-type>ipv4</nat-type>", "", 1), ``},
		{match + `<source-translation><static-ip><translated-address>x</translated-address></static-ip></source-translation>`, ``},
		{match + `<description>text</description>`, ``},
		{match + `<target><negate>no</negate></target>`, ``},
		{match + `<disabled>maybe</disabled>`, ``},
		{match + `<destination-translation><translated-port>70000</translated-port></destination-translation>`, ``},
		{match + `<service>any</service>`, ``},
		{match + `<tag/>`, ``},
	} {
		var entry ruleEntry
		if err := xml.Unmarshal([]byte(`<entry name="N" uuid="one" admin="ops">`+tc.body+`</entry>`), &entry); err != nil {
			t.Fatal(err)
		}
		got, err := entry.natConfiguration()
		if tc.want == "" {
			if err == nil {
				t.Errorf("accepted %s", tc.body)
			}
			continue
		}
		want := map[string]any{}
		if e := json.Unmarshal([]byte(tc.want), &want); e != nil {
			t.Fatal(e)
		}
		for key, value := range map[string]any{
			"name": "N", "nat_type": "ipv4", "service": "any", "to_interface": "any", "source_zones": []any{"B", "A"},
			"destination_zone": []any{"dmz"}, "source_addresses": []any{"any"}, "destination_addresses": []any{"any"},
		} {
			want[key] = value
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %v (%v), want %v", got, err, want)
		}
	}
}

func TestPanosV2TemplateZones(t *testing.T) {
	const zones = testDevice + "/vsys/entry[@name='vsys2']/zone/entry"
	for _, pushed := range []string{
		`<entry name="DMZ" ptpl="edge" src="tpl"><network><layer3/></network></entry>`,
		`<entry name="DMZ"><network><layer3><member src="tpl">ethernet1/1</member></layer3></network></entry>`,
	} {
		servePanosConfig(t, "PA-VM", map[string]string{zones: pushed + `<entry name="Local"><network><layer3/></network></entry>`})
		g, err := discover(t, "vsys", "vsys2", "zones")
		if err != nil || len(g.GetResources()) != 1 || !strings.Contains(objectID(t, g.GetResources()[0]), `"Local"`) {
			t.Errorf("expected only the local zone: %v", err)
		}
		if skipped := g.(*objectGenerator).skipped["values from a Panorama template"]; skipped != 1 {
			t.Errorf("counted %d skipped zones", skipped)
		}
		if _, err := discover(t, "vsys", "vsys2", "zones", "Type=zone;Name=name;Value=DMZ"); err == nil || !strings.Contains(err.Error(), "Panorama template") {
			t.Errorf("named template zone: %v", err)
		}
	}
}

func TestPanosV2InterfaceModes(t *testing.T) {
	const link = `<link-speed>auto</link-speed><link-duplex>auto</link-duplex><link-state>auto</link-state>`
	for service, path := range map[string]string{"ethernet_interfaces": "ethernet", "aggregate_interfaces": "aggregate-ethernet"} {
		path = testDevice + "/network/interface/" + path + "/entry"
		for body, valid := range map[string]bool{
			`<comment>Spare</comment>`: false, link: false, `<layer2/><layer3/>`: false,
			`<layer2/>`: true, link + `<layer3><units><entry name="x.1"/></units></layer3>`: true,
		} {
			servePanosConfig(t, "PA-VM", map[string]string{path: `<entry name="X">` + body + `</entry>`})
			if g, err := discover(t, "ngfw", localDevice, service); err != nil || (len(g.GetResources()) == 1) != valid {
				t.Errorf("%s %s: want imported=%v (%v)", service, body, valid, err)
			}
			filter := "Type=" + strings.TrimPrefix(v2Objects[service].kind, "panos_") + ";Name=name;Value=X"
			if _, err := discover(t, "ngfw", localDevice, service, filter); (err == nil) != valid {
				t.Errorf("%s %s: named interface: %v", service, body, err)
			}
		}
	}
	node := configNode{}
	if err := xml.Unmarshal([]byte(`<entry><layer3><units><entry name="x.1"/><entry name="x.2"/></units></layer3></entry>`), &node); err != nil || subinterfaces(&node) != 2 {
		t.Errorf("wrong subinterface count: %v", err)
	}
}
