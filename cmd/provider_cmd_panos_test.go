//go:build !tfm_select || tfm_panos

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/providers/panos"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/version"
)

func TestPanosExplicitV2Command(t *testing.T) {
	for _, test := range []struct {
		args []string
		plan bool
		want string
	}{
		{[]string{"--device-group=branch"}, false, "requires --panos-v2"},
		{[]string{"--panos-v2"}, false, "select one"},
		{[]string{"--panos-v2", "--vsys=one,two"}, false, "select one"},
		{[]string{"--panos-v2", "--vsys=one", "--device-group=shared"}, false, "either"},
		{[]string{"--panos-v2", "--device-group=../branch"}, false, "invalid import target"},
		{[]string{"--panos-v2", "--ngfw", "--template=edge"}, false, "either"},
		{[]string{"--template-stack=edge"}, false, "requires --panos-v2"},
		{[]string{"--panos-v2", "--vsys=one"}, true, "fresh import"},
	} {
		cmd := newCmdPanosImporter(ImportOptions{Plan: test.plan})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(append([]string{"--resources=addresses"}, test.args...))
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%v: want %q before discovery, got %v", test.args, test.want, err)
		}
	}
}

func TestPanosRejectsMixedAdaptersBeforeDiscovery(t *testing.T) {
	t.Setenv("PANOS_HOSTNAME", "")
	id := base64.StdEncoding.EncodeToString([]byte(`{"location":{"shared":{}},"name":"private-id"}`))
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--resources=*", "--filter=Type=address;Name=name;Value=Web"}, "--panos-v2"},
		{[]string{"--resources=firewall_objects", "--filter=panos_address=private-id"}, "--panos-v2"},
		{[]string{"--resources=firewall_objects,addresses"}, "--panos-v2"},
		{[]string{"--resources=*,address_groups"}, "--panos-v2"},
		{[]string{"--resources=*,application_groups"}, "--panos-v2"},
		{[]string{"--resources=firewall_objects", "--filter=panos_application_group=" + id}, "--panos-v2"},
		{[]string{"--resources=firewall_objects,services"}, "--panos-v2"},
		{[]string{"--resources=*,service_groups"}, "--panos-v2"},
		{[]string{"--resources=tags"}, "--panos-v2"},
		{[]string{"--resources=*,zones"}, "--panos-v2"},
		{[]string{"--resources=security_policy_rules"}, "--panos-v2"},
		{[]string{"--resources=firewall_policy", "--filter=panos_security_policy_rules=private-id"}, "--panos-v2"},
		{[]string{"--panos-v2", "--vsys=vsys2", "--resources=*,security_policy_rules"}, "explicit firewall"},
		{[]string{"--panos-v2", "--device-group=branch", "--resources=security_policy_rules"}, "firewall --vsys"},
		{[]string{"--panos-v2", "--vsys=vsys2", "--resources=*,nat_policy_rules"}, "explicit firewall"},
		{[]string{"--panos-v2", "--vsys=vsys2", "--resources=log_forwarding_profiles"}, "Panorama --device-group"},
		{[]string{"--panos-v2", "--vsys=vsys2", "--resources=ethernet_interfaces"}, "--ngfw"},
		{[]string{"--panos-v2", "--template=edge", "--resources=antivirus_profiles"}, "--device-group"},
		{[]string{"--resources=firewall_networking", "--filter=panos_zone=" + id}, "--panos-v2"},
		{[]string{"--panos-v2", "--device-group=shared", "--resources=*,zones"}, "firewall --vsys"},
		{[]string{"--resources=*", "--filter=Type=service;Name=name;Value=Web"}, "--panos-v2"},
		{[]string{"--resources=firewall_objects", "--filter=panos_service_group=" + id}, "--panos-v2"},
		{[]string{"--resources=*", "--filter=Type=administrative_tag;Name=id;Value=" + id}, "--panos-v2"},
		{[]string{"--panos-v2", "--vsys=vsys1", "--resources=*,firewall_objects"}, "unsupported service"},
	} {
		cmd := newCmdPanosImporter(ImportOptions{})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-id") || strings.Contains(err.Error(), id) {
			t.Errorf("%v: expected a safe adapter error before discovery, got %v", tc.args, err)
		}
	}
}

// The v1 command connects to the device before its first import scope.
func TestPanosReportsRefusedConnection(t *testing.T) {
	device := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `<response status="error" code="403"><result><msg>Invalid credentials.</msg></result></response>`)
	}))
	t.Cleanup(device.Close)
	target, err := url.Parse(device.URL)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"PANOS_HOSTNAME": target.Hostname(), "PANOS_PORT": target.Port(), "PANOS_USERNAME": "canary", "PANOS_PASSWORD": "canary",
		"PANOS_API_KEY": "", "PANOS_PROTOCOL": "https", "PANOS_VERIFY_CERTIFICATE": "false", "PANOS_TARGET": "", "PANOS_LOGGING": "",
	} {
		t.Setenv(name, value)
	}
	data := t.TempDir()
	plugin := filepath.Join(data, "providers", "registry.terraform.io", "paloaltonetworks", "panos", "1.8.3", runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(plugin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, "terraform-provider-panos_v1.8.3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("TF_DATA_DIR", data)
	run := &importRun{}
	root := newCmdRoot(run)
	root.SetErr(io.Discard)
	path := filepath.Join(t.TempDir(), "outcome.json")
	root.SetArgs([]string{"import", "panos", "--resources=firewall_objects", "--report=" + path, "--report-format=outcome"})
	if err := run.end(root.Execute()); err == nil || !strings.Contains(err.Error(), "Invalid credentials") {
		t.Fatalf("got %v", err)
	}
	if data := string(savedFile(t, path)); !strings.Contains(data, `"code": "authentication"`) || !strings.Contains(data, `"provider": "panos"`) || strings.Contains(data, "canary") {
		t.Errorf("got %s", data)
	}
}

func TestPanosPlanRejectsV2Replay(t *testing.T) {
	plan := ImportPlan{
		Version: version.Version, Provider: "panos", Args: []string{"vsys1", strings.Repeat("a", 64)},
		Options: ImportOptions{Resources: []string{"firewall_objects"}, PathPattern: "{output}/{service}", PathOutput: t.TempDir(), Output: "hcl"},
		ImportedResource: map[string][]terraformutils.Resource{
			"firewall_objects": {
				terraformutils.NewSimpleResource("vsys1:Web", "Web", "panos_address_object", "panos", nil),
				terraformutils.NewSimpleResource("vsys1:Servers", "Servers", "panos_address_group", "panos", nil),
				terraformutils.NewSimpleResource("vsys1:Web", "Web", "panos_application_group", "panos", nil),
				terraformutils.NewSimpleResource("vsys1:Web", "Web", "panos_service_group", "panos", nil),
				terraformutils.NewSimpleResource("vsys1:blue", "blue", "panos_administrative_tag", "panos", nil),
			},
			"firewall_networking": {terraformutils.NewSimpleResource("vsys1:dmz", "dmz", "panos_zone", "panos", nil)},
		},
	}
	if err := plan.checkCompatibility(); err != nil {
		t.Fatalf("v1 plan rejected: %v", err)
	}
	if err := ImportFromPlan(&panos.PanosProvider{V2: true}, &plan); err == nil || !strings.Contains(err.Error(), "fresh import") {
		t.Fatalf("expected v2 adapter to reject even v1 inventories: %v", err)
	}
	for _, change := range []func(*ImportPlan){
		func(p *ImportPlan) { p.Args = []string{"vsys1"} },
		func(p *ImportPlan) { p.Args = []string{"vsys", "vsys1"} },
		func(p *ImportPlan) { p.Args = []string{"v2:target"} },
		func(p *ImportPlan) { p.Options.Resources = []string{"addresses"} },
		func(p *ImportPlan) { p.Options.Resources = []string{"address_groups"} },
		func(p *ImportPlan) { p.Options.Resources = []string{"application_groups"} },
		func(p *ImportPlan) {
			p.ImportedResource = map[string][]terraformutils.Resource{
				"firewall_objects": {terraformutils.NewSimpleResource("eyJuYW1lIjoiV2ViIn0=", "Web", "panos_application_group", "panos", nil)},
			}
		},
		func(p *ImportPlan) { p.Options.Resources = []string{"service_groups"} },
		func(p *ImportPlan) { p.Options.Resources = []string{"tags"} },
		func(p *ImportPlan) { p.Options.Resources = []string{"zones"} },
		func(p *ImportPlan) { p.Options.Resources = []string{"security_policy_rules"} },
		func(p *ImportPlan) {
			p.ImportedResource = map[string][]terraformutils.Resource{
				"firewall_policy": {terraformutils.NewSimpleResource("vsys1:Web", "Web", "panos_security_policy_rules", "panos", nil)},
			}
		},
		func(p *ImportPlan) {
			p.ImportedResource = map[string][]terraformutils.Resource{
				"firewall_networking": {terraformutils.NewSimpleResource("eyJuYW1lIjoiZG16In0=", "dmz", "panos_zone", "panos", nil)},
			}
		},
		func(p *ImportPlan) {
			p.ImportedResource = map[string][]terraformutils.Resource{
				"firewall_objects": {terraformutils.NewSimpleResource("vsys1:Web", "Web", "panos_service", "panos", nil)},
			}
		},
		func(p *ImportPlan) {
			p.ImportedResource = map[string][]terraformutils.Resource{
				"firewall_objects": {terraformutils.NewSimpleResource("eyJuYW1lIjoiV2ViIn0=", "Web", "panos_service_group", "panos", nil)},
			}
		},
		func(p *ImportPlan) {
			tag := terraformutils.NewSimpleResource("vsys1:blue", "blue", "panos_administrative_tag", "panos", nil)
			tag.InstanceState.TypedAttributes = []byte(`{"location":{"shared":{}}}`)
			p.ImportedResource = map[string][]terraformutils.Resource{"firewall_objects": {tag}}
		},
		func(p *ImportPlan) {
			p.ImportedResource = map[string][]terraformutils.Resource{
				"firewall_objects": {terraformutils.NewSimpleResource("eyJuYW1lIjoiU2VydmVycyJ9", "Servers", "panos_address_group", "panos", nil)},
			}
		},
		func(p *ImportPlan) { p.Options.Filter = []string{"Type=panos_address;Name=name;Value=Web"} },
		func(p *ImportPlan) { p.ImportedResource["firewall_objects"][0].InstanceInfo.Type = "panos_address" },
	} {
		edited := plan
		change(&edited)
		if _, err := LoadPlanfile(writeReplayPlan(t, edited)); err == nil || !strings.Contains(err.Error(), "fresh import") {
			t.Fatalf("v2 replay was not rejected with recovery guidance: %v", err)
		}
	}
}

func TestPanosOutputIsBoundToDevice(t *testing.T) {
	inventory := func(host string) *ImportPlan {
		t.Setenv("PANOS_HOSTNAME", host)
		provider := &panos.PanosProvider{}
		return &ImportPlan{
			Provider: "panos", Args: provider.DiscoveryArgs(),
			Options: ImportOptions{Resources: []string{"firewall_objects"}},
			ImportedResource: map[string][]terraformutils.Resource{
				"firewall_objects": {{
					InstanceInfo:  &tfcompat.InstanceInfo{Type: "panos_address_object", Id: "panos_address_object.Web"},
					ResourceName:  "Web",
					InstanceState: &tfcompat.InstanceState{ID: "vsys1:Web"},
					Item:          map[string]any{"name": "Web"},
					Provider:      "panos",
				}},
			},
		}
	}
	first, second := inventory("fw-a.example.test"), inventory("fw-b.example.test")
	if first.outputOwner() == second.outputOwner() {
		t.Fatal("two firewalls with the same vsys own the same output")
	}
	if strings.Contains(strings.Join(first.Args, " "), "fw-a") {
		t.Fatal("plan arguments expose the device address")
	}
	dir := t.TempDir()
	if err := ExportPlanFile(first, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	if err := ExportPlanFile(second, dir, "plan.json"); err == nil || !strings.Contains(err.Error(), "different import scope") {
		t.Fatalf("replaced the plan of another device: %v", err)
	}
	if err := ExportPlanFile(first, dir, "plan.json"); err != nil {
		t.Fatalf("refused the same device: %v", err)
	}
	// Replay has no device settings, but keeps the owner recorded at discovery.
	saved, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if saved.outputOwner() != first.outputOwner() {
		t.Fatal("replay lost the device endpoint")
	}
}

func TestPanosPlanRejectsEveryV2Service(t *testing.T) {
	id := base64.StdEncoding.EncodeToString([]byte(`{"location":{"shared":{}},"name":"Web"}`))
	for service := range (&panos.PanosProvider{V2: true}).GetSupportedService() {
		plan := ImportPlan{Provider: "panos", Options: ImportOptions{Resources: []string{service}}}
		if err := plan.checkSelectors(); err == nil || !strings.Contains(err.Error(), "--panos-v2") {
			t.Errorf("v1 accepted the v2 service %s: %v", service, err)
		}
	}
	for _, kind := range []string{"panos_virtual_router", "panos_vlan", "panos_schedule", "panos_nat_policy_rules"} {
		row := terraformutils.NewSimpleResource(id, "Web", kind, "panos", nil)
		if err := checkSavedRow(&row); err == nil || !strings.Contains(err.Error(), "fresh import") {
			t.Errorf("v1 plan accepted a v2 %s: %v", kind, err)
		}
	}
	for _, id := range []string{"vsys1:default", "default"} {
		row := terraformutils.NewSimpleResource(id, "default", "panos_virtual_router", "panos", nil)
		if err := checkSavedRow(&row); err != nil {
			t.Errorf("rejected a v1 row: %v", err)
		}
	}
}
