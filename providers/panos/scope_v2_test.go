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
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

const (
	testDevice    = "/config/devices/entry[@name='localhost.localdomain']"
	notFoundReply = `<response status="success" code="7"><result/></response>`
)

// Serve one reply per XPath. Anything else is an unexpected device read.
func servePanosConfig(t *testing.T, model string, replies map[string]string) {
	t.Helper()
	usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("type") == "op" {
			fmt.Fprintf(w, `<response status="success"><result><system><model>%s</model><sw-version>11.1.0</sw-version></system></result></response>`, model)
			return
		}
		reply, ok := replies[r.FormValue("xpath")]
		if !ok || r.FormValue("action") != "get" {
			t.Errorf("unexpected device read %q", r.FormValue("xpath"))
		}
		if !strings.HasPrefix(reply, "<response") {
			reply = `<response status="success" code="19"><result>` + reply + `</result></response>`
		}
		fmt.Fprint(w, reply)
	})))
}

func discover(t *testing.T, kind, scope, service string, filters ...string) (terraformutils.ServiceGenerator, error) {
	t.Helper()
	setPanosPlugin(t, "2.0.15")
	p := PanosProvider{V2: true}
	if err := p.Init([]string{kind, scope}); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService(service, false); err != nil {
		t.Fatal(err)
	}
	g := p.GetService()
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	return g, g.InitResources()
}

func TestPanosV2EmptyCategory(t *testing.T) {
	const vsys, group = testDevice + "/vsys/entry", testDevice + "/device-group/entry"
	for _, tc := range []struct {
		name, model, kind, scope, path, category, scopePath, scopes string
		fails                                                       bool
	}{
		{"existing vsys", "PA-VM", "vsys", "vsys2", vsys + "[@name='vsys2']", notFoundReply, vsys, `<entry name="vsys1"/><entry name="vsys2"/>`, false},
		{"existing device group", "Panorama", "device_group", "branch", group + "[@name='branch']", notFoundReply, group, `<entry name="branch"/>`, false},
		{"shared", "Panorama", "device_group", "shared", "/config/shared", notFoundReply, "", "", false},
		{"mistyped vsys", "PA-VM", "vsys", "vsys3", vsys + "[@name='vsys3']", notFoundReply, vsys, `<entry name="vsys1"/>`, true},
		{"no device group", "Panorama", "device_group", "branch", group + "[@name='branch']", notFoundReply, group, notFoundReply, true},
		{"scope denied", "PA-VM", "vsys", "vsys2", vsys + "[@name='vsys2']", notFoundReply, vsys, `<response status="error" code="16"/>`, true},
		{"category denied", "PA-VM", "vsys", "vsys2", vsys + "[@name='vsys2']", `<response status="error" code="16"/>`, "", "", true},
		{"truncated", "PA-VM", "vsys", "vsys2", vsys + "[@name='vsys2']", `<response status="success" code="19"><result total-count="3" count="1"><entry name="Web"><color>color1</color></entry></result></response>`, "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := map[string]string{tc.path + "/tag/entry": tc.category}
			if tc.scopePath != "" {
				replies[tc.scopePath+"/@name"] = tc.scopes
			}
			servePanosConfig(t, tc.model, replies)
			g, err := discover(t, tc.kind, tc.scope, "tags")
			if (err != nil) != tc.fails || len(g.GetResources()) != 0 {
				t.Fatalf("expected failure=%v, got %v with %d objects", tc.fails, err, len(g.GetResources()))
			}
		})
	}
}

var deviceGroupObjects = map[string]string{
	"addresses":          ``,
	"address_groups":     `<static><member>A</member></static>`,
	"application_groups": `<members><member>ssl</member></members>`,
	"services":           `<protocol><tcp><port>80</port></tcp></protocol>`,
	"service_groups":     `<members><member>A</member></members>`,
	"tags":               `<color>color1</color>`,
}

func TestPanosV2InheritedObjects(t *testing.T) {
	for service, body := range deviceGroupObjects {
		t.Run(service, func(t *testing.T) {
			path := testDevice + "/device-group/entry[@name='branch']/" + v2Objects[service].xpath + "/entry"
			if service == "addresses" {
				path += "/@name"
			}
			servePanosConfig(t, "Panorama", map[string]string{path: `<entry name="Local" loc="branch">` + body + `</entry><entry name="Parent" loc="shared">` + body + `</entry>`})
			g, err := discover(t, "device_group", "branch", service)
			if err != nil {
				t.Fatal(err)
			}
			rows := g.GetResources()
			if len(rows) != 1 {
				t.Fatalf("expected only the local object, got %d", len(rows))
			}
			if id, _ := base64.StdEncoding.DecodeString(rows[0].InstanceState.ID); !strings.Contains(string(id), `"Local"`) {
				t.Fatalf("scheduled an inherited object: %s", id)
			}
			typed := "Type=" + strings.TrimPrefix(v2Objects[service].kind, "panos_") + ";Name=name;Value=Parent"
			if _, err := discover(t, "device_group", "branch", service, typed); err == nil {
				t.Fatal("silently dropped an explicitly named inherited object")
			}
		})
	}
}

func TestPanosV2NamedUnsupportedObject(t *testing.T) {
	const dynamic = `<entry name="Dynamic"><dynamic><filter>blue</filter></dynamic></entry>`
	servePanosConfig(t, "PA-VM", map[string]string{testDevice + "/vsys/entry[@name='vsys2']/address-group/entry": dynamic})
	id := base64.StdEncoding.EncodeToString([]byte(`{"location":{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}},"name":"Dynamic"}`))
	for _, filter := range []string{"panos_address_group=" + id, "Type=address_group;Name=name;Value=Dynamic", "Name=name;Value=Dynamic"} {
		if _, err := discover(t, "vsys", "vsys2", "address_groups", filter); err == nil || !strings.Contains(err.Error(), "Dynamic") {
			t.Errorf("%s: explicit selection was dropped: %v", filter, err)
		}
	}
	for _, filters := range [][]string{nil, {"Type=address_group;Name=description;Value=Web"}} {
		if g, err := discover(t, "vsys", "vsys2", "address_groups", filters...); err != nil || len(g.GetResources()) != 0 {
			t.Errorf("%v: expected a skipped object, got %v", filters, err)
		}
	}
}

func TestPanosV2NamedMissingObject(t *testing.T) {
	const vsys = testDevice + "/vsys/entry"
	id := base64.StdEncoding.EncodeToString([]byte(`{"location":{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}},"name":"blue"}`))
	for name, tags := range map[string]string{"unused category": notFoundReply, "other object": `<entry name="amber"/>`} {
		t.Run(name, func(t *testing.T) {
			servePanosConfig(t, "PA-VM", map[string]string{vsys + "[@name='vsys2']/tag/entry": tags, vsys + "/@name": `<entry name="vsys2"/>`})
			for _, filter := range []string{"Type=administrative_tag;Name=name;Value=blue", "panos_administrative_tag=" + id} {
				if _, err := discover(t, "vsys", "vsys2", "tags", filter); err == nil || !strings.Contains(err.Error(), "does not exist") {
					t.Errorf("%s: missing object reported as success: %v", filter, err)
				}
			}
			// The same name can exist for another kind of object.
			if g, err := discover(t, "vsys", "vsys2", "tags", "Name=name;Value=blue"); err != nil || len(g.GetResources()) != 0 {
				t.Errorf("untyped name: %v", err)
			}
		})
	}
}

func TestPanosV2DisableOverride(t *testing.T) {
	const identity = `"location":{"device_group":{"name":"branch","panorama_device":"localhost.localdomain"}},"name":"Web"`
	setPanosPlugin(t, "2.0.15")
	for value, valid := range map[string]bool{"yes": true, "no": true, "invalid": false} {
		p := PanosProvider{V2: true}
		if err := p.Init([]string{"device_group", "branch"}); err != nil {
			t.Fatal(err)
		}
		if err := p.InitService("addresses", false); err != nil {
			t.Fatal(err)
		}
		r := terraformutils.NewSimpleResource(base64.StdEncoding.EncodeToString([]byte(`{`+identity+`}`)), "web", "panos_address", "panos", nil)
		r.Item = map[string]any{"name": "Web", "fqdn": "web.example.test", "disable_override": value}
		r.InstanceState.TypedAttributes = json.RawMessage(`{` + identity + `,"fqdn":"web.example.test","disable_override":"` + value + `"}`)
		g := p.GetService()
		g.SetResources([]terraformutils.Resource{r})
		if err := g.PostConvertHook(); (err == nil) != valid || g.GetResources()[0].Item["disable_override"] != value {
			t.Errorf("address override %q: %v", value, err)
		}
	}
}

// Device text must evaluate to itself, not to a reference or a function call.
func TestPanosV2LiteralText(t *testing.T) {
	const identity = `"location":{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}},"name":"Web"`
	setPanosPlugin(t, "2.0.15")
	for service, fields := range map[string]string{
		"addresses":          `"fqdn":"web.example.test","tags":[%s]`,
		"address_groups":     `"static":[%s]`,
		"application_groups": `"members":[%s]`,
		"services":           `"protocol":{"tcp":{"destination_port":"80"}},"tags":[%s]`,
		"service_groups":     `"members":[%s]`,
		"tags":               `"color":null`,
		"zones":              `"network":{"layer3":[%s]}`,
	} {
		for _, text := range []string{"cost ${center}", "${path.module}", "%{if}", "<<EOF"} {
			p := PanosProvider{V2: true}
			if err := p.Init([]string{"vsys", "vsys2"}); err != nil {
				t.Fatal(err)
			}
			if err := p.InitService(service, false); err != nil {
				t.Fatal(err)
			}
			kind := v2Objects[service].kind
			r := terraformutils.NewSimpleResource(base64.StdEncoding.EncodeToString([]byte(`{`+identity+`}`)), "web", kind, "panos", nil)
			r.Item = map[string]any{"name": "Web", "description": text}
			if service == "addresses" {
				r.Item["fqdn"] = "web.example.test"
			}
			r.InstanceState.TypedAttributes = json.RawMessage(`{` + identity + `,` + strings.ReplaceAll(fields, "%s", fmt.Sprintf("%q", text)) + `}`)
			r.ObjectArguments = []string{"location", "network", "protocol"}
			g := p.GetService()
			g.SetResources([]terraformutils.Resource{r})
			if err := g.PostConvertHook(); err != nil {
				t.Fatalf("%s: %v", service, err)
			}
			out, err := terraformutils.HclPrintResource(g.GetResources(), nil, "hcl", true)
			if err != nil {
				t.Fatal(err)
			}
			file, diags := hclsyntax.ParseConfig(out, "main.tf", hcl.InitialPos)
			if diags.HasErrors() {
				t.Fatalf("%s: %s\n%s", service, diags, out)
			}
			attrs, _ := file.Body.(*hclsyntax.Body).Blocks[0].Body.JustAttributes()
			found := 0
			for name, attr := range attrs {
				value, diags := attr.Expr.Value(&hcl.EvalContext{})
				if diags.HasErrors() {
					t.Fatalf("%s.%s is not a literal: %s\n%s", service, name, diags, out)
				}
				switch name {
				case "description":
					found++
					if value.AsString() != text {
						t.Errorf("%s: %q became %q", service, text, value.AsString())
					}
				case "static", "members", "tags":
					found++
					if got := value.AsValueSlice()[0].AsString(); got != text {
						t.Errorf("%s.%s: %q became %q", service, name, text, got)
					}
				case "network":
					found++
					if got := value.GetAttr("layer3").AsValueSlice()[0].AsString(); got != text {
						t.Errorf("zone member %q became %q", text, got)
					}
				}
			}
			if want := 1 + strings.Count(fields, "%s"); found != want {
				t.Fatalf("%s: checked %d of %d fields\n%s", service, found, want, out)
			}
		}
	}
}

// The CLI prints ProviderFailure, which withholds everything but guidance.
func TestPanosV2VisibleFailures(t *testing.T) {
	const systems = testDevice + "/vsys/entry"
	const tags = systems + "[@name='vsys2']/tag/entry"
	const blue = "Type=administrative_tag;Name=name;Value=blue"
	id := "panos_administrative_tag=" + base64.StdEncoding.EncodeToString([]byte(`{"location":{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}},"name":"blue"}`))
	for _, tc := range []struct{ name, filter, tags, systems, want string }{
		{"missing name", blue, `<entry name="red"/>`, "", `"blue" does not exist`},
		{"missing ID", id, `<entry name="red"/>`, "", `"blue" does not exist`},
		{"unsupported", blue, `<entry name="blue"><color>color18</color></entry>`, "", `cannot import panos_administrative_tag "blue"`},
		{"mistyped vsys", "Name=name;Value=blue", notFoundReply, `<entry name="vsys1"/>`, `vsys "vsys2" does not exist`},
		{"incomplete list", blue, `<response status="success"><result total-count="2" count="1"/></response>`, "", "incomplete object list"},
		{"denied", blue, `<response status="error" code="16"><msg><line>private-canary</line></msg></response>`, "", "details withheld"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			servePanosConfig(t, "PA-VM", map[string]string{tags: tc.tags, systems + "/@name": tc.systems})
			_, err := discover(t, "vsys", "vsys2", "tags", tc.filter)
			if err == nil {
				t.Fatal("expected a failure")
			}
			if got := importreport.ProviderFailure("resource discovery", err).Error(); !strings.Contains(got, tc.want) || strings.Contains(got, "private-canary") {
				t.Errorf("want %q without the device response, got %q", tc.want, got)
			}
		})
	}
	// An inherited object does not hide the local one of the same name.
	servePanosConfig(t, "PA-VM", map[string]string{tags: `<entry name="blue"/><entry name="blue" loc="shared"/>`})
	if g, err := discover(t, "vsys", "vsys2", "tags", blue); err != nil || len(g.GetResources()) != 1 {
		t.Errorf("local object refused: %v", err)
	}
}

func TestPanosV1ReplayKeepsDevice(t *testing.T) {
	setPanosPlugin(t, "1.11.1")
	t.Setenv("PANOS_HOSTNAME", "fw-a.example.test")
	p := PanosProvider{}
	if err := p.Init([]string{"vsys1"}); err != nil {
		t.Fatal(err)
	}
	saved := p.DiscoveryArgs()
	t.Setenv("PANOS_HOSTNAME", "fw-b.example.test")
	if err := p.Init(saved); err != nil {
		t.Fatal(err)
	}
	if got := p.DiscoveryArgs(); p.vsys != "vsys1" || !slices.Equal(got, saved) {
		t.Errorf("replay changed the device or vsys: %q instead of %q", got, saved)
	}
	if err := p.Init([]string{"vsys2"}); err != nil || slices.Equal(p.DiscoveryArgs(), saved) {
		t.Errorf("fresh import kept the saved device: %v", err)
	}
	if err := p.Init(append(saved, "extra")); err == nil {
		t.Error("accepted unexpected plan arguments")
	}
}
