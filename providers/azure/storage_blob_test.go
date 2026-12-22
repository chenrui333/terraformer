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
)

const (
	testAccountID     = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/demo"
	testContainerPath = testAccountID + "/blobServices/default/containers"
	testBlobEndpoint  = "https://demo.blob.core.usgovcloudapi.net/"
)

type blobTransport struct {
	secondPageFails bool
	filtered        bool
	endpoint        string
	mixedAccounts   bool
}

func (tr blobTransport) Do(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || !strings.HasPrefix(req.Header.Get("Authorization"), "Bearer ") {
		return nil, fmt.Errorf("unexpected request method or auth for %s", req.URL.Path)
	}
	contentType := "application/json"
	var body string
	switch req.URL.Path {
	case "/subscriptions/sub/resourcegroups":
		body = `{"value":[{"name":"rg","managedBy":"/subscriptions/sub/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/c"}]}`
	case strings.TrimSuffix(testAccountID, "/demo"), "/subscriptions/sub/providers/Microsoft.Storage/storageAccounts":
		if tr.mixedAccounts {
			body = `{"value":[{"id":"` + testAccountID + `","name":"demo","properties":{"primaryEndpoints":{"blob":"` + testBlobEndpoint + `"}}},{"id":"` + strings.TrimSuffix(testAccountID, "/demo") + `/other","name":"other","properties":{"primaryEndpoints":{"blob":"https://other.z13.blob.storage.azure.net/"}}}]}`
			break
		}
		if tr.endpoint == "" {
			tr.endpoint = testBlobEndpoint
		}
		body = `{"value":[{"id":"` + testAccountID + `","name":"demo","properties":{"primaryEndpoints":{"blob":"` + tr.endpoint + `"}}},{"kind":"FileStorage"}]}`
	case testContainerPath:
		body = `{"value":[{"name":"$logs"},{"name":"$root","id":"` + testContainerPath + `/$root"},{"name":"docs","id":"` + testContainerPath + `/docs"}],"nextLink":"https://management.azure.com/next"}`
	case "/next":
		body = `{"value":[{"name":"assets","id":"` + testContainerPath + `/assets"}]}`
	case "/docs", "/assets", "/$root":
		if tr.endpoint == "" {
			tr.endpoint = testBlobEndpoint
		}
		if "https://"+req.URL.Host != strings.TrimSuffix(tr.endpoint, "/") || req.URL.Query().Get("include") != "" || req.URL.Query().Get("comp") != "list" || (tr.filtered && req.URL.Path == "/assets") {
			return nil, fmt.Errorf("unexpected data plane request %s", req.URL)
		}
		contentType = "application/xml"
		name, marker := "dir//a %?#.txt", ""
		if tr.filtered {
			name = req.URL.Query().Get("prefix")
			if name != "later.txt" && name != "a #.txt" && name != "sub/folder/file.txt" {
				return nil, fmt.Errorf("unexpected prefix %q", name)
			}
		} else if req.URL.Path == "/docs" {
			switch req.URL.Query().Get("marker") {
			case "":
				marker = "next"
			case "next":
				if tr.secondPageFails {
					return nil, fmt.Errorf("second page failed")
				}
				name = "later.txt"
			default:
				return nil, fmt.Errorf("unexpected marker")
			}
		}
		body = `<EnumerationResults><Blobs><Blob><Name>` + name + `</Name><Properties><BlobType>BlockBlob</BlobType></Properties></Blob></Blobs><NextMarker>` + marker + `</NextMarker></EnumerationResults>`
	default:
		return nil, fmt.Errorf("unexpected storage request: %s", req.URL.Path)
	}
	return &http.Response{Request: req, StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func testStorageProvider(t *testing.T, selector string, transport blobTransport) *AzureProvider {
	t.Helper()
	options := &arm.ClientOptions{}
	options.Transport = transport
	options.Retry.MaxRetries = -1
	provider := &AzureProvider{
		config:        providerConfig{SubscriptionID: "sub", Environment: "usgovernment"},
		resourceGroup: "rg",
		clientOptions: options,
		credential:    &stubTokenCredential{token: azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}},
	}
	if err := provider.InitService(selector, false); err != nil {
		t.Fatal(err)
	}
	return provider
}

func TestStorageDiscovery(t *testing.T) {
	t.Setenv("ARM_STORAGE_USE_AZUREAD", "true")
	containers := testStorageProvider(t, "storage_container", blobTransport{}).Service
	if err := containers.InitResources(); err != nil {
		t.Fatal(err)
	}
	got := containers.GetResources()
	if len(got) != 2 || got[1].InstanceState.ID != testContainerPath+"/assets" || got[1].InstanceState.Attributes["storage_account_id"] != testAccountID {
		t.Fatalf("unexpected container inventory: %+v", got)
	}
	blobs := testStorageProvider(t, "storage_blob", blobTransport{}).Service
	if err := blobs.InitResources(); err != nil {
		t.Fatal(err)
	}
	got = blobs.GetResources()
	if len(got) != 3 || got[0].InstanceState.ID != testBlobEndpoint+"docs/dir//a%20%25%3F%23.txt" || got[1].InstanceState.ID != testBlobEndpoint+"docs/later.txt" ||
		got[2].InstanceState.Attributes["storage_container_id"] != testContainerPath+"/assets" || got[0].ResourceName == got[2].ResourceName {
		t.Fatalf("unexpected blob inventory: %+v", got)
	}
	got[0].InstanceState.Attributes["source_uri"] = "unsafe"
	got[0].InstanceState.SetTypedAttributes([]byte(`{"source_uri":"unsafe","type":"Block"}`))
	got[0].Item = map[string]any{"source_uri": "unsafe"}
	if err := blobs.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got[0])
	if err != nil || strings.Contains(string(raw), "unsafe") || string(got[0].InstanceState.TypedAttributes) != `{"type":"Block"}` {
		t.Fatal("copy source not safely removed")
	}
}

func TestStorageBlobEndpointRejection(t *testing.T) {
	t.Setenv("ARM_STORAGE_USE_AZUREAD", "true")
	for _, endpoint := range []string{
		"http://demo.blob.core.usgovcloudapi.net", "https://other.blob.core.usgovcloudapi.net",
		"https://user@demo.blob.core.usgovcloudapi.net", testBlobEndpoint + "?unsafe", testBlobEndpoint + "#unsafe", testBlobEndpoint + "path",
		"https://demo.blob.core.windows.net/", "https://demo.blob.core.usgovcloudapi.net.untrusted.example/",
		"https://demo.z13.blob.storage.azure.net/",
	} {
		err := testStorageProvider(t, "storage_blob", blobTransport{endpoint: endpoint}).Service.InitResources()
		if err == nil || !strings.Contains(err.Error(), "invalid primary blob endpoint") || strings.Contains(err.Error(), endpoint) {
			t.Fatalf("expected redacted rejection for %s, got %v", endpoint, err)
		}
	}
}

func TestStorageBlobCloudEndpoints(t *testing.T) {
	t.Setenv("ARM_STORAGE_USE_AZUREAD", "true")
	for _, tc := range []struct {
		environment, endpoint string
	}{
		{"public", "https://demo.blob.core.windows.net/"},
		{"china", "https://demo.blob.core.chinacloudapi.cn"},
		{"usgovernment", testBlobEndpoint},
	} {
		p := testStorageProvider(t, "storage_blob", blobTransport{endpoint: tc.endpoint})
		p.config.Environment = tc.environment
		if err := p.InitService("storage_blob", false); err != nil {
			t.Fatal(err)
		}
		if err := p.Service.InitResources(); err != nil {
			t.Fatal(err)
		}
		want := strings.TrimSuffix(tc.endpoint, "/") + "/docs/later.txt"
		if got := p.Service.GetResources(); len(got) != 3 || got[1].InstanceState.ID != want {
			t.Fatalf("expected blob ID %s, got %+v", want, got)
		}
	}
}

func TestStorageExplicitRoot(t *testing.T) {
	t.Setenv("ARM_STORAGE_USE_AZUREAD", "true")
	for selector, id := range map[string]string{
		"storage_container": testContainerPath + "/$root",
		"storage_blob":      testBlobEndpoint + "$root/a%20%23.txt",
	} {
		service := testStorageProvider(t, selector, blobTransport{filtered: true}).Service
		if err := service.ParseFilters([]string{selector + "='" + id + "'"}); err != nil {
			t.Fatal(err)
		}
		if err := service.InitResources(); err != nil {
			t.Fatal(err)
		}
		service.InitialCleanup()
		if got := service.GetResources(); len(got) != 1 || got[0].InstanceState.ID != id {
			t.Fatalf("unexpected root inventory for %s: %+v", selector, got)
		}
	}
}

func TestStorageContainerRejectsLegacyFilter(t *testing.T) {
	service := testStorageProvider(t, "storage_container", blobTransport{}).Service
	for _, filter := range []string{
		"azurerm_storage_container='" + testBlobEndpoint + "private-name'",
		"Name=id;Value='" + testBlobEndpoint + "private-name'",
		"Name=id;Value=" + testBlobEndpoint + "private-name",
		"storage_container=" + testAccountID,
		"storage_container=" + testContainerPath + "/",
		"storage_container=" + testContainerPath + "/private-name/",
		"storage_container=" + testContainerPath + "/private-name/child",
		"Name=id;Value=" + testContainerPath + "/private-name/child",
	} {
		if err := service.ParseFilters([]string{filter}); err == nil || !strings.Contains(err.Error(), "ARM container ID") || strings.Contains(err.Error(), "private-name") {
			t.Errorf("expected redacted migration guidance, got %v", err)
		}
	}
}

func TestStorageMixedGlobalIDs(t *testing.T) {
	// The unrelated account's container list is not readable.
	service := testStorageProvider(t, "storage_container", blobTransport{mixedAccounts: true}).Service
	id := testContainerPath + "/assets"
	if err := service.ParseFilters([]string{"Name=id;Value=" + testAccountID + ":" + id + ":'" + testBlobEndpoint + "docs/later.txt'"}); err != nil {
		t.Fatal(err)
	}
	if err := service.InitResources(); err != nil {
		t.Fatal(err)
	}
	service.InitialCleanup()
	if got := service.GetResources(); len(got) != 1 || got[0].InstanceState.ID != id {
		t.Fatalf("unexpected mixed-filter inventory: %+v", got)
	}
}

func TestStoragePrefixedExactIDs(t *testing.T) {
	t.Setenv("ARM_STORAGE_USE_AZUREAD", "true")
	for _, tc := range []struct{ selector, filterID, wantID string }{
		{"storage_container", testContainerPath + "/$root", testContainerPath + "/$root"},
		{"storage_blob", testBlobEndpoint + "docs/sub%2ffolder%2F%66ile.txt", testBlobEndpoint + "docs/sub/folder/file.txt"},
	} {
		service := testStorageProvider(t, tc.selector, blobTransport{filtered: true, mixedAccounts: true}).Service
		if err := service.ParseFilters([]string{"Type=azurerm_" + tc.selector + ";Name=id;Value='" + tc.filterID + "'"}); err != nil {
			t.Fatal(err)
		}
		if err := service.InitResources(); err != nil {
			t.Fatal(err)
		}
		service.InitialCleanup()
		if got := service.GetResources(); len(got) != 1 || got[0].InstanceState.ID != tc.wantID {
			t.Fatalf("unexpected inventory for %s: %+v", tc.selector, got)
		}
	}
}

func TestStorageBlobScope(t *testing.T) {
	t.Setenv("ARM_STORAGE_USE_AZUREAD", "false")
	if err := testStorageProvider(t, "storage_blob", blobTransport{}).Service.InitResources(); err == nil || !strings.Contains(err.Error(), "ARM_STORAGE_USE_AZUREAD") {
		t.Fatalf("expected auth guidance, got %v", err)
	}
	t.Setenv("ARM_STORAGE_USE_AZUREAD", "true")
	if err := testStorageProvider(t, "storage_blob", blobTransport{secondPageFails: true}).Service.InitResources(); err == nil || !strings.Contains(err.Error(), "second page failed") {
		t.Fatalf("expected page error, got %v", err)
	}
	blobs := testStorageProvider(t, "storage_blob", blobTransport{filtered: true, mixedAccounts: true}).Service
	if err := blobs.ParseFilters([]string{"storage_blob='" + testBlobEndpoint + "docs/later.txt'"}); err != nil {
		t.Fatal(err)
	}
	if err := blobs.InitResources(); err != nil {
		t.Fatal(err)
	}
	blobs.InitialCleanup()
	if got := blobs.GetResources(); len(got) != 1 || got[0].InstanceState.ID != testBlobEndpoint+"docs/later.txt" {
		t.Fatalf("unexpected filtered inventory: %+v", got)
	}
}

func TestStorageManagedGroups(t *testing.T) {
	t.Setenv("ARM_STORAGE_USE_AZUREAD", "true")
	for _, tc := range []struct{ selector, exact string }{
		{"storage_account", testAccountID},
		{"storage_container", testContainerPath + "/assets"},
		{"storage_blob", testBlobEndpoint + "docs/later.txt"},
	} {
		for _, exact := range []bool{false, true} {
			provider := testStorageProvider(t, tc.selector, blobTransport{filtered: exact, mixedAccounts: true})
			provider.resourceGroup = ""
			if err := provider.InitService(tc.selector, false); err != nil {
				t.Fatal(err)
			}
			want := []string{}
			if exact {
				want = append(want, tc.exact)
				if err := provider.Service.ParseFilters([]string{tc.selector + "='" + tc.exact + "'"}); err != nil {
					t.Fatal(err)
				}
			}
			checkService(t, provider, want, "")
		}
	}
}
