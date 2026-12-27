// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v9"
	"github.com/chenrui333/terraformer/internal/credentialtest"
)

const (
	siteRoot = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Web/sites"
	planRoot = "/subscriptions/sub/resourceGroups/plans/providers/Microsoft.Web/serverfarms"
)

type webTransport struct {
	linuxReads int
	denyLinux  bool
}

func (tr *webTransport) Do(req *http.Request) (*http.Response, error) {
	var body string
	switch req.URL.Path {
	case siteRoot, "/subscriptions/sub/providers/Microsoft.Web/sites":
		body = `{"value":[{"kind":"app","name":"first","id":"` + siteRoot + `/first","properties":{"serverFarmId":"` + planRoot + `/shared"}},{"kind":"functionapp,linux"},{"kind":"app,workflowapp"}],"nextLink":"https://management.azure.com/next"}`
	case "/subscriptions/sub/resourcegroups":
		body = `{"value":[{"name":"rg"}]}`
	case "/next":
		body = `{"value":[{"kind":"app,linux,container","name":"next","id":"` + siteRoot + `/next","properties":{"serverFarmId":"` + planRoot + `/shared"}},{"kind":"app","name":"win","id":"` + siteRoot + `/win","properties":{"serverFarmId":"` + planRoot + `/other"}}]}`
	case planRoot + "/shared":
		tr.linuxReads++
		if tr.denyLinux {
			return nil, fmt.Errorf("unexpected access to unrelated Linux plan")
		}
		body = `{"kind":"Linux"}`
	case planRoot + "/other":
		body = `{"kind":"app"}`
	default:
		return nil, fmt.Errorf("unexpected web discovery: %s", req.URL.Path)
	}
	return &http.Response{Request: req, StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestWebAppPlanDiscovery(t *testing.T) {
	for _, group := range []string{"", "rg"} {
		tr := &webTransport{}
		opts := &arm.ClientOptions{}
		opts.Transport = tr
		opts.Retry.MaxRetries = -1
		p := AzureProvider{config: providerConfig{SubscriptionID: "sub"}, resourceGroup: group, clientOptions: opts,
			credential: &stubTokenCredential{token: azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}}}
		if err := p.InitService("app_service", false); err != nil {
			t.Fatal(err)
		}
		if err := p.Service.InitResources(); err != nil {
			t.Fatal(err)
		}
		got := p.Service.GetResources()
		if len(got) != 3 || tr.linuxReads != 1 || got[0].InstanceInfo.Type != "azurerm_linux_web_app" || got[1].InstanceState.ID != siteRoot+"/next" || got[2].InstanceInfo.Type != "azurerm_windows_web_app" {
			t.Fatalf("unexpected web apps: %+v", got)
		}
		r := &got[0]
		r.InstanceState.Attributes["site_config.0.application_stack.0.docker_registry_password"] = "unsafe"
		r.InstanceState.Attributes["site_credential.0.password"] = "unsafe"
		r.InstanceState.SetTypedAttributes([]byte(`{"name":"first","app_settings":{"secret":"unsafe"},"site_config":[{"application_stack":[{"docker_registry_password":"unsafe","docker_image_name":"keep"}]}]}`))
		r.Item = map[string]any{"connection_string": "unsafe", "site_config": []map[string]any{{"application_stack": []map[string]any{{"docker_registry_password": "unsafe"}}}}}
		if err := credentialtest.Convert(p.Service); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(r)
		if err != nil || strings.Contains(string(raw), "unsafe") || !strings.Contains(string(raw), "keep") {
			t.Error("web app output did not preserve only safe settings")
		}
		if err := p.InitService("app_service", false); err != nil {
			t.Fatal(err)
		}
		if err := p.Service.ParseFilters([]string{"Type=azurerm_windows_web_app;Name=name;Value=win", "resource_group=rg"}); err != nil {
			t.Fatal(err)
		}
		if err := p.Service.InitResources(); err != nil {
			t.Fatal(err)
		}
		if selected := p.Service.GetResources(); len(selected) != 1 || selected[0].InstanceState.ID != siteRoot+"/win" {
			t.Fatalf("typed Web App filter retained a sibling: %+v", selected)
		}
		tr.denyLinux = true
		for _, filter := range []string{"Type=azurerm_windows_web_app;Name=id;Value=", "Name=id;Value="} {
			if err := p.InitService("app_service", false); err != nil {
				t.Fatal(err)
			}
			if err := p.Service.ParseFilters([]string{filter + siteRoot + "/win"}); err != nil {
				t.Fatal(err)
			}
			if err := p.Service.InitResources(); err != nil {
				t.Fatal(err)
			}
			if selected := p.Service.GetResources(); len(selected) != 1 || selected[0].InstanceState.ID != siteRoot+"/win" {
				t.Fatalf("incorrect ID selection for %s: %+v", filter, selected)
			}
		}
	}
}

func TestManagedDiskOmitUnsetLimits(t *testing.T) {
	g := &DiskGenerator{}
	g.AppendSimpleResource("empty", "empty", "azurerm_managed_disk")
	g.AppendSimpleResource("configured", "configured", "azurerm_managed_disk")
	empty, configured := &g.Resources[0], &g.Resources[1]
	empty.Item = map[string]any{"disk_size_gb": "0", "public_network_access_enabled": "false"}
	configured.Item = map[string]any{}
	limits := map[string]any{
		"disk_iops_read_only": "200", "disk_iops_read_write": "500",
		"disk_mbps_read_only": "100", "disk_mbps_read_write": "200",
		"max_shares": json.Number("2"), "upload_size_bytes": "1073742336",
	}
	for key, value := range limits {
		empty.InstanceState.Attributes[key] = "0"
		empty.Item[key] = "0"
		configured.Item[key] = value
	}
	empty.Item["max_shares"] = json.Number("0")

	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	for key, want := range limits {
		if _, ok := empty.Item[key]; ok || empty.InstanceState.Attributes[key] != "0" {
			t.Errorf("%s: expected zero only in refreshed state", key)
		}
		if got := configured.Item[key]; got != want {
			t.Errorf("%s: got %v, want %v", key, got, want)
		}
	}
	if empty.Item["disk_size_gb"] != "0" || empty.Item["public_network_access_enabled"] != "false" {
		t.Errorf("lost valid zero or false value: %v", empty.Item)
	}
}

func TestPacketCaptureTargets(t *testing.T) {
	const root = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Compute/"
	p := &armnetwork.PacketCaptureResultProperties{
		StorageLocation:         &armnetwork.PacketCaptureStorageLocation{FilePath: to.Ptr("/var/captures/example.cap")},
		BytesToCapturePerPacket: to.Ptr(int64(0)),
		TotalBytesPerSession:    to.Ptr(int64(1024)),
		TimeLimitInSeconds:      to.Ptr(int32(60)),
	}
	for _, tc := range []struct{ target, want string }{
		{"virtualMachines/vm", "azurerm_virtual_machine_packet_capture"},
		{"virtualMachineScaleSets/pool", "azurerm_virtual_machine_scale_set_packet_capture"},
		{"virtualMachineScaleSets/pool/virtualMachines/0", ""},
		{"disks/example", ""},
	} {
		p.Target = to.Ptr(root + tc.target)
		if got := packetCaptureType(p); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.target, got, tc.want)
		}
	}
	p.Target = to.Ptr(root + "virtualMachines/vm")
	for _, destination := range []*armnetwork.PacketCaptureStorageLocation{
		nil, {}, {FilePath: to.Ptr(""), StorageID: to.Ptr("")},
		{LocalPath: to.Ptr("/var/captures/example.cap")}, {FilePath: to.Ptr("/var/captures/example.txt")},
		{StorageID: to.Ptr(root + "virtualMachines/vm")},
	} {
		p.StorageLocation = destination
		if packetCaptureType(p) != "" {
			t.Errorf("accepted unusable storage location: %+v", destination)
		}
	}
	p.StorageLocation = &armnetwork.PacketCaptureStorageLocation{StorageID: to.Ptr("/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/example")}
	if packetCaptureType(p) != "azurerm_virtual_machine_packet_capture" {
		t.Fatal("storage-account-only capture rejected")
	}
	p.TargetType = to.Ptr(armnetwork.PacketCaptureTargetTypeAzureVMSS)
	if packetCaptureType(p) != "" {
		t.Error("conflicting capture type was accepted")
	}
	p.TargetType = nil
	p.ContinuousCapture = to.Ptr(true)
	if packetCaptureType(p) != "" {
		t.Error("continuous capture was accepted")
	}
}

func TestAzureFilterMigration(t *testing.T) {
	p := &AzureProvider{}
	if err := p.ValidateFilters([]string{"azurerm_=private-id"}, nil); err == nil || strings.Contains(err.Error(), "private-id") {
		t.Errorf("invalid type must not become a global filter: %v", err)
	}
	for _, kind := range []string{"sql_failover_group", "azurerm_sql_active_directory_administrator", "app_service", "network_packet_capture", "mysql_server"} {
		err := p.ValidateFilters([]string{kind + "=private-id"}, nil)
		if err == nil || !strings.Contains(err.Error(), "regenerate") || strings.Contains(err.Error(), "private-id") {
			t.Errorf("%s: expected redacted migration guidance, got %v", kind, err)
		}
	}
	if err := p.InitService("app_service", false); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.ParseFilters([]string{"azurerm_linux_web_app=" + siteRoot + "/first"}); err != nil {
		t.Fatal(err)
	}
	g := p.Service.(*AppServiceGenerator)
	g.AppendSimpleResource(siteRoot+"/first", "first", "azurerm_linux_web_app")
	g.AppendSimpleResource(siteRoot+"/second", "second", "azurerm_linux_web_app")
	g.InitialCleanup()
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != siteRoot+"/first" {
		t.Fatal("prefixed ID filter did not restrict discovery")
	}
}
