// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const gcpPlugin = `<plugins><entry><name>gcp</name><version>1.0.0</version><installed>yes</installed></entry></plugins>`

// legacyDevice has one object named x1 in every category that v1 reads.
type legacyDevice struct {
	model   string
	reads   []string
	replies map[string]string // by the end of the XPath, or by operation
}

func (d *legacyDevice) reply(r *http.Request) string {
	request := r.FormValue("xpath")
	var result string
	switch cmd := r.FormValue("cmd"); {
	case strings.Contains(cmd, "<system>"):
		return `<response status="success"><result><system><model>` + d.model + `</model><sw-version>10.1.0</sw-version></system></result></response>`
	case strings.Contains(cmd, "<plugins>"):
		request, result = "plugins", gcpPlugin
	case cmd != "":
		request, result = "parents", `<dg-hierarchy><dg name="x1"/></dg-hierarchy>`
	case strings.HasSuffix(request, "/@name"):
		result = `<entry name="x1"/>`
	case strings.Contains(request, "/member["):
		result = `<member>x1</member>`
	case strings.HasSuffix(request, "/vsys"):
		const list = `<member>x1</member>`
		result = `<vsys><entry name="x1"><import><network><interface>` + list + `</interface><virtual-router>` + list + `</virtual-router><vlan>` + list + `</vlan></network></import></entry></vsys>`
	case strings.Contains(request, "/aggregate-ethernet/"):
		result = `<entry name="x1"><layer2/></entry>`
	case strings.Contains(request, "/ethernet/"):
		result = `<entry name="x1"><layer3/></entry>`
	default:
		result = `<system><hostname>fw</hostname></system>`
	}
	d.reads = append(d.reads, request)
	for end, reply := range d.replies {
		if strings.HasSuffix(request, end) {
			return reply
		}
	}
	return `<response status="success"><result>` + result + `</result></response>`
}

func (d *legacyDevice) discover(t *testing.T, service string) ([]terraformutils.Resource, error) {
	t.Helper()
	d.reads = nil
	p := PanosProvider{}
	if err := p.Init([]string{"vsys1"}); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService(service, false); err != nil {
		t.Fatal(err)
	}
	g := p.GetService()
	err := g.InitResources()
	return g.GetResources(), err
}

func serveLegacyDevice(t *testing.T, model string) *legacyDevice {
	t.Helper()
	setPanosPlugin(t, "1.11.1")
	d := &legacyDevice{model: model}
	usePanosAPIServer(t, httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, d.reply(r))
	})))
	log.SetOutput(&bytes.Buffer{})
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return d
}

var failedReplies = map[string]string{
	"denied":     `<response status="error" code="16"><msg><line>private-canary</line></msg></response>`,
	"proxy page": `<html><body>private-canary</body></html>`,
	"truncated":  `<response status="success"><result total-count="2" count="1"><entry name="x1"/></result></response>`,
}

// Fail each read in turn. An import that ignores any of them would publish an
// inventory without the objects behind it.
func TestPanosV1EveryFailedReadStopsImport(t *testing.T) {
	for service := range (&PanosProvider{}).GetSupportedService() {
		t.Run(service, func(t *testing.T) {
			model := "PA-VM"
			if strings.HasPrefix(service, "panorama_") {
				model = "Panorama"
			}
			d := serveLegacyDevice(t, model)
			rows, err := d.discover(t, service)
			if err != nil || len(rows) == 0 {
				t.Fatalf("healthy device: %d resources, %v", len(rows), err)
			}
			reads := slices.Clone(d.reads)
			slices.Sort(reads)
			for _, read := range slices.Compact(reads) {
				if read == "plugins" && service != "panorama_plugins" {
					continue // read by the SDK at login, and used only for plugins
				}
				for name, reply := range failedReplies {
					if name == "truncated" && !strings.HasPrefix(read, "/") {
						continue // only configuration replies have counts
					}
					d.replies = map[string]string{read: reply}
					_, err := d.discover(t, service)
					if err == nil {
						t.Errorf("%s reply for %s was ignored", name, read)
						continue
					}
					if got := importreport.ProviderFailure("resource discovery", err).Error(); !strings.Contains(got, "panos: cannot read ") || strings.Contains(got, "private-canary") {
						t.Errorf("%s reply for %s: unsafe or missing reason: %s", name, read, got)
					}
				}
			}
		})
	}
}

func TestPanosV1EmptyAndDeletedObjects(t *testing.T) {
	const ethernet = "/network/interface/ethernet/entry"
	names := func(rows []terraformutils.Resource, kind string) (ids []string) {
		for _, r := range rows {
			if r.InstanceInfo.Type == kind {
				ids = append(ids, r.InstanceState.ID)
			}
		}
		return ids
	}
	withoutImports := map[string]string{"/vsys": `<response status="success"><result><vsys><entry name="x1"/></vsys></result></response>`}
	for _, tc := range []struct {
		name, model, service, kind string
		replies                    map[string]string
		want                       []string
		log                        string
	}{
		{"unused category", "PA-VM", "firewall_objects", "panos_address_object", map[string]string{"/address/entry/@name": notFoundReply}, nil, ""},
		{"other categories remain", "PA-VM", "firewall_objects", "panos_service_object", map[string]string{"/address/entry/@name": notFoundReply}, []string{"vsys1:x1"}, ""},
		{"no templates", "Panorama", "panorama_networking", "panos_panorama_ethernet_interface", map[string]string{"/template/entry/@name": notFoundReply}, nil, ""},
		{"not in this vsys", "PA-VM", "firewall_networking", "panos_ethernet_interface", map[string]string{"/member[@name='x1']": notFoundReply, "/member[text()='x1']": notFoundReply}, nil, ""},
		{"deleted after list", "PA-VM", "firewall_networking", "panos_ethernet_interface", map[string]string{
			ethernet + "/@name":       `<response status="success"><result><entry name="x1"/><entry name="x2"/></result></response>`,
			ethernet + "[@name='x1']": notFoundReply,
		}, []string{"vsys1:x2"}, `"x1": deleted during discovery`},
		{"deleted from template", "Panorama", "panorama_networking", "panos_panorama_ethernet_interface", map[string]string{ethernet + "[@name='x1']": notFoundReply}, nil, `"x1": deleted during discovery`},
		{"template vsys without imports", "Panorama", "panorama_networking", "panos_panorama_zone", withoutImports, []string{"x1::x1:x1"}, ""},
		{"plugin not installed", "Panorama", "panorama_plugins", "panos_panorama_gcp_account", map[string]string{"plugins": `<response status="success"><result><plugins/></result></response>`}, nil, "GCP plugin is not installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := serveLegacyDevice(t, tc.model)
			var output bytes.Buffer
			log.SetOutput(&output)
			d.replies = tc.replies
			rows, err := d.discover(t, tc.service)
			if err != nil {
				t.Fatal(err)
			}
			if got := names(rows, tc.kind); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if !strings.Contains(output.String(), tc.log) || tc.log == "" && strings.Contains(output.String(), "skipping") {
				t.Errorf("want log %q, got %s", tc.log, &output)
			}
		})
	}
}

// The device answers "object not found" for every category of a missing vsys.
func TestPanosSelectVsys(t *testing.T) {
	const list = "/vsys/entry/@name"
	for _, tc := range []struct {
		name, model string
		vsys        []string
		reply       string
		want        []string
		err         string
	}{
		{"all", "PA-VM", nil, "", []string{"x1"}, ""},
		{"existing and shared", "PA-VM", []string{"x1", "shared"}, "", []string{"x1", "shared"}, ""},
		{"mistyped", "PA-VM", []string{"x1", "x2"}, "", nil, `vsys "x2" does not exist`},
		{"none", "PA-VM", nil, notFoundReply, nil, "no virtual systems"},
		{"denied", "PA-VM", []string{"x1"}, failedReplies["denied"], nil, "cannot list virtual systems"},
		{"proxy page", "PA-VM", nil, failedReplies["proxy page"], nil, "cannot list virtual systems"},
		{"Panorama label", "Panorama", []string{"any"}, "", []string{"any"}, ""},
		{"Panorama default", "Panorama", nil, "", []string{"shared"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := serveLegacyDevice(t, tc.model)
			if tc.reply != "" {
				d.replies = map[string]string{list: tc.reply}
			}
			got, _, err := SelectVsys(tc.vsys)
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if (err == nil) != (tc.err == "") || err != nil && (!strings.Contains(err.Error(), tc.err) || strings.Contains(err.Error(), "private-canary")) {
				t.Errorf("want error %q, got %v", tc.err, err)
			}
		})
	}
}
