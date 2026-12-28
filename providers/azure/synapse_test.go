// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Resource Manager has no list of managed private endpoints. Each workspace
// serves its own, and accepts only tokens for Synapse.
func TestSynapseManagedPrivateEndpoints(t *testing.T) {
	const (
		workspaces = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Synapse/workspaces"
		id         = workspaces + "/demo"
		collection = "/managedVirtualNetworks/default/managedPrivateEndpoints"
		endpoint   = "https://demo.dev.azuresynapse.usgovcloudapi.net"
	)
	discover := func(dev string, status int, second string, filters ...string) ([]string, []importreport.Skip, error) {
		transport := blobReply(func(req *http.Request) (int, string) {
			if req.URL.Host == "management.azure.com" {
				switch req.URL.Path {
				case workspaces:
					return http.StatusOK, fmt.Sprintf(`{"value":[{"id":%q,"name":"demo","properties":{"managedVirtualNetwork":"default","connectivityEndpoints":{"dev":%q}}}]}`, id, dev)
				case id + "/sqlPools", id + "/bigDataPools", id + "/firewallRules", strings.TrimSuffix(workspaces, "workspaces") + "privateLinkHubs":
					return http.StatusOK, `{"value":[]}`
				}
				return http.StatusNotFound, `{}`
			}
			if req.Header.Get("Authorization") != "Bearer https://dev.azuresynapse.usgovcloudapi.net/.default" {
				return http.StatusUnauthorized, `{}`
			}
			if got := "https://" + req.URL.Host + req.URL.Path; got != endpoint+collection {
				t.Errorf("unexpected request %s", got)
			}
			if req.URL.Query().Get("page") == "2" {
				return status, second
			}
			return http.StatusOK, `{"value":[{"name":"synapse-ws-sql--demo","properties":{"isReserved":true}},{"name":"lake","properties":{}}],
				"nextLink":"` + endpoint + collection + `?api-version=2020-12-01&page=2"}`
		})
		options := &arm.ClientOptions{DisableRPRegistration: true}
		options.Transport, options.Retry.MaxRetries = transport, -1
		p := &AzureProvider{config: providerConfig{SubscriptionID: "sub"}, clientOptions: options, credential: &scopeCredential{}, resourceGroup: "rg"}
		if err := p.InitService("synapse", false); err != nil {
			t.Fatal(err)
		}
		var skips importreport.Skips
		p.Service.CollectSkips(&skips)
		if err := p.Service.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		err := p.Service.InitResources()
		var ids []string
		for _, r := range p.Service.GetResources() {
			ids = append(ids, r.InstanceState.ID)
		}
		return ids, skips.All(), err
	}

	const last = `{"value":[{"name":"vault"}],"nextLink":""}`
	ids, skips, err := discover(endpoint, http.StatusOK, last)
	if want := []string{id, id + collection + "/lake", id + collection + "/vault"}; err != nil || !slices.Equal(ids, want) {
		t.Errorf("got %v and %v, want %v", ids, err, want)
	}
	if len(skips) != 1 || skips[0].Reason != importreport.ReasonProviderManaged || skips[0].Objects != 1 {
		t.Errorf("got skips %v, want the reserved endpoint", skips)
	}
	// Other types of the workspace need no access to its own API.
	if _, _, err := discover("", http.StatusOK, last, "synapse_workspace="+id); err != nil {
		t.Errorf("read endpoints that no filter selects: %v", err)
	}
	for name, tc := range map[string]struct {
		dev, second string
		status      int
	}{
		"refused page":      {endpoint, `{}`, http.StatusForbidden},
		"other host":        {endpoint, `{"value":[],"nextLink":"https://example.test/"}`, http.StatusOK},
		"repeated page":     {endpoint, `{"value":[],"nextLink":"` + endpoint + collection + `?api-version=2020-12-01"}`, http.StatusOK},
		"no list":           {endpoint, `{}`, http.StatusOK},
		"no endpoint":       {"", last, http.StatusOK},
		"foreign endpoint":  {"https://demo.example.test", last, http.StatusOK},
		"another workspace": {"https://other.dev.azuresynapse.net", last, http.StatusOK},
	} {
		if _, _, err := discover(tc.dev, tc.status, tc.second); err == nil {
			t.Errorf("%s: reported a complete list", name)
		}
	}
}

// One workspace can refuse access without stopping an import from another.
func TestSynapseReadsOnlySelectedWorkspaces(t *testing.T) {
	const workspaces = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Synapse/workspaces"
	const collection = "/managedVirtualNetworks/default/managedPrivateEndpoints"
	workspace := func(name string) string {
		return fmt.Sprintf(`{"id":"%s/%s","name":%q,"properties":{"managedVirtualNetwork":"default","connectivityEndpoints":{"dev":"https://%s.dev.azuresynapse.net"}}}`, workspaces, name, name, name)
	}
	options := &arm.ClientOptions{DisableRPRegistration: true}
	options.Retry.MaxRetries = -1
	options.Transport = blobReply(func(req *http.Request) (int, string) {
		switch {
		case req.URL.Host == "open.dev.azuresynapse.net":
			return http.StatusOK, `{"value":[{"name":"lake"}]}`
		case req.URL.Host != "management.azure.com":
			return http.StatusForbidden, `{}`
		case req.URL.Path == workspaces:
			return http.StatusOK, `{"value":[` + workspace("closed") + "," + workspace("open") + `]}`
		}
		return http.StatusOK, `{"value":[]}`
	})
	p := &AzureProvider{config: providerConfig{SubscriptionID: "sub"}, clientOptions: options, credential: &scopeCredential{}, resourceGroup: "rg"}
	if err := p.InitService("synapse", false); err != nil {
		t.Fatal(err)
	}
	want := workspaces + "/open" + collection + "/lake"
	if err := p.Service.ParseFilters([]string{"synapse_managed_private_endpoint=" + want}); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.InitResources(); err != nil {
		t.Fatalf("read a workspace that the filter does not select: %v", err)
	}
	if got := p.Service.GetResources(); !slices.ContainsFunc(got, func(r terraformutils.Resource) bool { return r.InstanceState.ID == want }) {
		t.Errorf("got %d resources without the selected endpoint", len(got))
	}
}
