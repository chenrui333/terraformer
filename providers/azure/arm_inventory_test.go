// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	inventoryRoot = "/subscriptions/sub/resourceGroups/rg/providers/"
	identityID    = inventoryRoot + "Microsoft.ManagedIdentity/userAssignedIdentities/orders"
	federationID  = identityID + "/federatedIdentityCredentials/worker"
	clusters      = inventoryRoot + "Microsoft.ContainerService/managedClusters"
	pgServers     = inventoryRoot + "Microsoft.DBforPostgreSQL/flexibleServers"
)

type inventoryTransport struct {
	bodies   map[string]string
	requests []string
}

func (tr *inventoryTransport) Do(req *http.Request) (*http.Response, error) {
	tr.requests = append(tr.requests, req.URL.Path)
	body, ok := tr.bodies[req.URL.Path]
	if !ok || req.Method != "GET" || req.URL.Host != "management.azure.com" || len(tr.requests) > len(tr.bodies) {
		return nil, fmt.Errorf("unexpected ARM request: %s", req.URL.Path)
	}
	return &http.Response{Request: req, StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func inventoryProvider(t *testing.T, selector string, tr *inventoryTransport, filters ...string) *AzureProvider {
	t.Helper()
	opts := &arm.ClientOptions{DisableRPRegistration: true}
	opts.Transport = tr
	opts.Retry.MaxRetries = -1
	p := &AzureProvider{config: providerConfig{SubscriptionID: "sub", TenantID: "tenant"}, resourceGroup: "rg", clientOptions: opts,
		credential: &stubTokenCredential{token: azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}}}
	if err := p.InitService(selector, false); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestManagedIdentityScope(t *testing.T) {
	t.Run("unscoped tenant", func(t *testing.T) {
		p := &AzureProvider{config: providerConfig{SubscriptionID: "sub"}, clientOptions: &arm.ClientOptions{}, credential: &stubTokenCredential{}}
		if err := p.InitService("managed_identity", false); err != nil {
			t.Fatal(err)
		}
		if err := p.Service.ParseFilters([]string{"user_assigned_identity=" + identityID}); err != nil {
			t.Fatal(err)
		}
		if err := p.Service.InitResources(); err == nil || !strings.Contains(err.Error(), "ARM_TENANT_ID") {
			t.Fatalf("expected missing tenant rejection, got %v", err)
		}
	})
	for _, tc := range []struct {
		name, id, tenant, issuer string
		reads                    int
		accepted                 bool
	}{
		{"subscription", strings.Replace(federationID, "/sub/", "/other/", 1), "tenant", "", 0, false},
		{"group", strings.Replace(federationID, "/rg/", "/other/", 1), "tenant", "", 0, false},
		{"encoded path", federationID + "%2fother", "tenant", "", 0, false},
		{"tenant", federationID, "other", "", 1, false},
		{"missing tenant", federationID, "", "", 1, false},
		{"issuer credentials", federationID, "tenant", "https://example.org/?token=private", 2, false},
		{"child only", federationID, "TENANT", "https://example.org/", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &inventoryTransport{bodies: map[string]string{
				identityID:   `{"id":"` + identityID + `","name":"orders","location":"eastus","properties":{"tenantId":"` + tc.tenant + `","principalId":"p","clientId":"c"}}`,
				federationID: `{"id":"` + federationID + `","name":"worker","properties":{"issuer":"` + tc.issuer + `","subject":"worker","audiences":["api://AzureADTokenExchange"]}}`,
			}}
			p := inventoryProvider(t, "managed_identity", tr, "azurerm_federated_identity_credential="+tc.id)
			err := p.Service.InitResources()
			got := p.Service.GetResources()
			if len(tr.requests) != tc.reads {
				t.Fatalf("unexpected reads: %v", tr.requests)
			}
			if tc.accepted {
				if err != nil || len(got) != 1 || got[0].InstanceState.ID != federationID || got[0].InstanceInfo.Type != "azurerm_federated_identity_credential" {
					t.Fatalf("expected only federation, got %v, %v", got, err)
				}
			} else if err == nil || len(got) != 0 || strings.Contains(err.Error(), "private") {
				t.Fatalf("unsafe identity selection: %v, %v", got, err)
			}
		})
	}
}

func TestAKSInventoryScope(t *testing.T) {
	const root = "https://management.azure.com" + clusters + "?api-version=2026-07-01"
	for _, next := range []string{root, strings.Replace(root, "management.azure.com", "other.example", 1), strings.Replace(root, "/sub/", "/other/", 1)} {
		tr := &inventoryTransport{bodies: map[string]string{clusters: `{"value":[],"nextLink":"` + next + `"}`}}
		p := inventoryProvider(t, "aks", tr)
		if err := p.Service.InitResources(); err == nil || len(tr.requests) != 1 {
			t.Errorf("followed repeated or out-of-scope continuation: %v, %v", tr.requests, err)
		}
	}
	const pools = clusters + "/apps/agentPools"
	tr := &inventoryTransport{bodies: map[string]string{
		clusters: `{"value":[{"id":"` + clusters + `/apps","name":"apps","properties":{"provisioningState":"Succeeded"}}]}`,
		pools:    `{"value":[{"id":"` + clusters + `/other/agentPools/worker","name":"worker","properties":{"provisioningState":"Succeeded","mode":"User","type":"VirtualMachineScaleSets","vmSize":"Standard_D4s_v5","count":2}}]}`,
	}}
	p := inventoryProvider(t, "aks", tr)
	if err := p.Service.InitResources(); err == nil || len(tr.requests) != 2 || len(p.Service.GetResources()) != 0 {
		t.Fatalf("did not reject a pool from a different cluster: %v, %v", tr.requests, err)
	}
}

func TestAKSExactPoolScope(t *testing.T) {
	const parent = clusters + "/apps"
	const worker = parent + "/agentPools/worker"
	tr := &inventoryTransport{bodies: map[string]string{
		parent: `{"id":"` + parent + `","name":"apps","properties":{"provisioningState":"Succeeded"}}`,
		worker: `{"id":"` + worker + `","name":"worker","properties":{"provisioningState":"Succeeded","mode":"User","type":"VirtualMachineScaleSets","vmSize":"Standard_D4s_v5","count":2}}`,
	}}
	p := inventoryProvider(t, "aks", tr, "azurerm_kubernetes_cluster_node_pool="+worker)
	if err := p.Service.InitResources(); err != nil {
		t.Fatal(err)
	}
	if got := p.Service.GetResources(); len(got) != 1 || got[0].InstanceState.ID != worker || len(tr.requests) != 2 {
		t.Fatalf("wrong scoped pool selection: %v, %v", got, tr.requests)
	}
	tr.requests = nil
	p = inventoryProvider(t, "aks", tr, "kubernetes_cluster_node_pool="+worker, "Name=id;Value="+parent+"/agentPools/other")
	if err := p.Service.InitResources(); err != nil || len(tr.requests) != 0 || len(p.Service.GetResources()) != 0 {
		t.Fatalf("contradictory filters must not trigger discovery: %v, %v", tr.requests, err)
	}
}

func TestPostgresTypedChildScope(t *testing.T) {
	const dbs = pgServers + "/apps/databases"
	tr := &inventoryTransport{bodies: map[string]string{
		pgServers + "/apps": `{"id":"` + pgServers + `/apps","name":"apps","properties":{"state":"Ready","network":{"publicNetworkAccess":"Enabled"}}}`,
		dbs + "/orders":     `{"id":"` + dbs + `/orders","name":"orders","properties":{"charset":"UTF8","collation":"C"}}`,
	}}
	p := inventoryProvider(t, "postgresql_flexible", tr, "postgresql_flexible_server_database="+dbs+"/orders")
	if err := p.Service.InitResources(); err != nil {
		t.Fatal(err)
	}
	if got := p.Service.GetResources(); len(got) != 1 || got[0].InstanceState.ID != dbs+"/orders" {
		t.Fatalf("wrong PostgreSQL child selection: %v", got)
	}
}

func lowerGroups(s string) string {
	return strings.ReplaceAll(s, "/resourceGroups/", "/resourcegroups/")
}

func aksWorker(id, state string) string {
	return `{"id":"` + id + `","name":"worker","properties":{"provisioningState":"` + state + `","mode":"User","type":"VirtualMachineScaleSets","vmSize":"Standard_D4s_v5","count":2}}`
}

func aksCluster(state string) string {
	return `{"id":"` + clusters + `/apps","name":"apps","properties":{"provisioningState":"` + state + `"}}`
}

// checkService also applies the ID cleanup that the import command runs.
func checkService(t *testing.T, p *AzureProvider, want []string, wantErr string) {
	t.Helper()
	err := p.Service.InitResources()
	if wantErr != "" {
		if err == nil || !strings.Contains(importreport.ProviderFailure("discovery", err).Error(), wantErr) {
			t.Fatalf("want error %q, got %v", wantErr, err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	p.Service.InitialCleanup()
	got := []string{}
	for _, r := range p.Service.GetResources() {
		got = append(got, r.InstanceState.ID)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
}

func TestInventoryCanonicalIDs(t *testing.T) {
	const parent = clusters + "/apps"
	const worker = parent + "/agentPools/worker"
	bodies := map[string]string{
		clusters:               `{"value":[` + lowerGroups(aksCluster("Succeeded")) + `]}`,
		parent:                 aksCluster("Succeeded"),
		parent + "/agentPools": `{"value":[` + aksWorker(lowerGroups(worker), "Succeeded") + `]}`,
		worker:                 aksWorker(lowerGroups(worker), "Succeeded"),
		identityID:             `{"id":"` + lowerGroups(identityID) + `","name":"orders","location":"eastus","properties":{"tenantId":"tenant","principalId":"p","clientId":"c"}}`,
		federationID:           `{"id":"` + lowerGroups(federationID) + `","name":"worker","properties":{"issuer":"https://example.org/","subject":"worker","audiences":["a"]}}`,
	}
	for _, tt := range []struct{ name, selector, filter, want string }{
		{"listed pool", "aks", "", worker},
		{"selected pool", "aks", "kubernetes_cluster_node_pool=" + lowerGroups(worker), worker},
		{"untyped pool ID", "aks", "Name=id;Value=" + strings.ToLower(worker[:len(inventoryRoot)]) + worker[len(inventoryRoot):], worker},
		{"identity", "managed_identity", "user_assigned_identity=" + lowerGroups(identityID), identityID},
		{"federation", "managed_identity", "federated_identity_credential=" + strings.Replace(lowerGroups(federationID), "federatedIdentityCredentials", "federatedidentitycredentials", 1), federationID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var filters []string
			if tt.filter != "" {
				filters = []string{tt.filter}
			}
			checkService(t, inventoryProvider(t, tt.selector, &inventoryTransport{bodies: bodies}, filters...), []string{tt.want}, "")
		})
	}
}

func TestInventoryStates(t *testing.T) {
	const pools = clusters + "/apps/agentPools"
	for _, tt := range []struct {
		name, cluster, pool string
		exact               bool
		want                []string
		wantErr             string
	}{
		{"cluster upgrading", "Upgrading", "Succeeded", false, nil, "retry the import"},
		{"pool scaling", "Succeeded", "Scaling", false, nil, "retry the import"},
		{"failed cluster", "Failed", "Succeeded", false, []string{}, ""},
		{"failed pool", "Succeeded", "Failed", false, []string{}, ""},
		{"selected pool of failed cluster", "Failed", "Succeeded", true, nil, "cannot be imported"},
		{"selected failed pool", "Succeeded", "Failed", true, nil, "cannot be imported"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr := &inventoryTransport{bodies: map[string]string{
				clusters:           `{"value":[` + aksCluster(tt.cluster) + `]}`,
				clusters + "/apps": aksCluster(tt.cluster),
				pools:              `{"value":[` + aksWorker(pools+"/worker", tt.pool) + `]}`,
				pools + "/worker":  aksWorker(pools+"/worker", tt.pool),
			}}
			var filters []string
			if tt.exact {
				filters = []string{"kubernetes_cluster_node_pool=" + pools + "/worker"}
			}
			checkService(t, inventoryProvider(t, "aks", tr, filters...), tt.want, tt.wantErr)
		})
	}
	const db = pgServers + "/apps/databases/orders"
	const rule = pgServers + "/apps/firewallRules/office"
	for _, tt := range []struct{ name, state, filter, wantErr string }{
		{"server updating", "Updating", "", "retry the import"},
		{"server stopped", "Stopped", "", ""},
		{"selected database on stopped server", "Stopped", "postgresql_flexible_server_database=" + db, "cannot be imported"},
		{"selected rule on private server", "Ready", "postgresql_flexible_server_firewall_rule=" + rule, "public network access"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := `{"id":"` + pgServers + `/apps","name":"apps","properties":{"state":"` + tt.state + `","network":{"publicNetworkAccess":"Disabled"}}}`
			tr := &inventoryTransport{bodies: map[string]string{pgServers: `{"value":[` + server + `]}`, pgServers + "/apps": server}}
			var filters []string
			if tt.filter != "" {
				filters = []string{tt.filter}
			}
			checkService(t, inventoryProvider(t, "postgresql_flexible", tr, filters...), []string{}, tt.wantErr)
		})
	}
}

func TestContinuationPathEscaping(t *testing.T) {
	first, err := url.Parse("https://management.azure.com/subscriptions/sub/resourceGroups/rg(prod)/providers/x?api-version=1")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"/subscriptions/sub/resourcegroups/rg%28prod%29/providers/x": true,
		"/subscriptions/sub/resourceGroups/rg(prod)/providers%2Fx":   false,
		"/subscriptions/sub/resourceGroups/rg%28dev%29/providers/x":  false,
	} {
		next, err := url.Parse("https://management.azure.com" + path)
		if err != nil {
			t.Fatal(err)
		}
		if got := samePath(next, first); got != want {
			t.Errorf("continuation %s accepted: %v", path, got)
		}
	}
}

func TestNetworkSkipsManagedGroups(t *testing.T) {
	const root = "/subscriptions/sub"
	for _, tt := range []struct{ selector, kind, collection, child string }{
		{"network_security_group", "network_security_group", "networkSecurityGroups", "securityRules"},
		{"route_table", "route_table", "routeTables", "routes"},
	} {
		id := func(group string) string {
			return root + "/resourceGroups/" + group + "/providers/Microsoft.Network/" + tt.collection + "/main"
		}
		item := func(group string) string { return `{"id":"` + id(group) + `","name":"main"}` }
		const aks, custom = "mc_apps_eastus", "nodes"
		bodies := map[string]string{
			root + "/resourcegroups":                               `{"value":[{"name":"MC_apps_eastus","managedBy":"/cluster"},{"name":"nodes","managedBy":"/cluster"},{"name":"rg"}]}`,
			root + "/providers/Microsoft.Network/" + tt.collection: `{"value":[` + item(aks) + `,` + item(custom) + `,` + item("rg") + `]}`,
			root + "/providers/Microsoft.Network/routeFilters":     `{"value":[]}`,
		}
		for _, group := range []string{aks, custom, "rg"} {
			bodies[id(group)+"/"+tt.child] = `{"value":[]}`
		}
		for _, sel := range []struct {
			filters []string
			group   string
			want    []string
		}{
			{nil, "", []string{id("rg")}},
			{[]string{tt.kind + "=" + id(custom)}, "", []string{id(custom)}},
			{nil, aks, []string{id(aks)}},
		} {
			tr := &inventoryTransport{bodies: bodies}
			p := inventoryProvider(t, tt.selector, tr)
			p.resourceGroup = sel.group
			if sel.group != "" {
				scoped := root + "/resourceGroups/" + sel.group + "/providers/Microsoft.Network/"
				tr.bodies = map[string]string{scoped + tt.collection: `{"value":[` + item(sel.group) + `]}`,
					scoped + "routeFilters": `{"value":[]}`, id(sel.group) + "/" + tt.child: `{"value":[]}`}
			}
			if err := p.InitService(tt.selector, false); err != nil {
				t.Fatal(err)
			}
			if err := p.Service.ParseFilters(sel.filters); err != nil {
				t.Fatal(err)
			}
			checkService(t, p, sel.want, "")
		}
	}
}
