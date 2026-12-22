// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
)

const groupsPath = "/subscriptions/sub/resourcegroups"

// managedTransport lists one object in each group and nothing below them. It
// rejects reads below a managed group unless one was selected.
type managedTransport struct {
	path, listing string
	groups        string // replaces the group list; "none" rejects reading it
	allowManaged  bool
}

const clusterID = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/c"

const groupList = `{"value":[{"id":"/subscriptions/sub/resourceGroups/rg","name":"rg"},
	{"id":"/subscriptions/sub/resourceGroups/owned","name":"owned","managedBy":"platform-team"},
	{"id":"/subscriptions/sub/resourceGroups/MC_apps","name":"MC_apps","managedBy":"` + clusterID + `"},
	{"id":"/subscriptions/sub/resourceGroups/nodes","name":"nodes","managedBy":"/SUBSCRIPTIONS/sub/resourcegroups/rg/providers/x/y/z"}]}`

func (tr managedTransport) Do(req *http.Request) (*http.Response, error) {
	body := `{"value":[]}`
	switch path := req.URL.Path; {
	case path == groupsPath:
		if body = tr.groups; body == "" {
			body = groupList
		} else if body == "none" {
			return nil, errors.New("listed the resource groups")
		}
	case path == groupsPath+"/nodes":
		body = `{"id":"/subscriptions/sub/resourceGroups/nodes","name":"nodes","managedBy":"` + clusterID + `"}`
	case strings.EqualFold(path, tr.path):
		body = tr.listing
	case !tr.allowManaged && !strings.Contains(path, "/resourceGroups/rg/") && !strings.Contains(path, "/resourceGroups/owned/"):
		// Empty sibling collections of the same selector.
		if strings.Contains(strings.ToLower(path), "/resourcegroups/") {
			return nil, fmt.Errorf("read a managed object: %s", path)
		}
	}
	return &http.Response{Request: req, StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestManagedGroupsAreSkipped(t *testing.T) {
	for _, tt := range []struct {
		selector, kind, collection string
		children                   bool
	}{
		{"analysis", "analysis_services_server", "Microsoft.AnalysisServices/servers", false},
		{"application_gateway", "application_gateway", "Microsoft.Network/applicationGateways", false},
		{"container", "container_group", "Microsoft.ContainerInstance/containerGroups", false},
		{"container", "container_registry", "Microsoft.ContainerRegistry/registries", true},
		{"cosmosdb", "cosmosdb_account", "Microsoft.DocumentDB/databaseAccounts", true},
		{"data_factory", "data_factory", "Microsoft.DataFactory/factories", true},
		{"database", "mssql_server", "Microsoft.Sql/servers", false},
		{"databricks", "databricks_workspace", "Microsoft.Databricks/workspaces", false},
		{"disk", "managed_disk", "Microsoft.Compute/disks", false},
		{"dns", "dns_zone", "Microsoft.Network/dnsZones", false},
		{"eventhub", "eventhub_namespace", "Microsoft.EventHub/namespaces", true},
		{"keyvault", "key_vault", "Microsoft.KeyVault/vaults", false},
		{"load_balancer", "lb", "Microsoft.Network/loadBalancers", false},
		{"log_analytics", "log_analytics_workspace", "Microsoft.OperationalInsights/workspaces", false},
		{"management_lock", "management_lock", "Microsoft.Authorization/locks", false},
		{"network_interface", "network_interface", "Microsoft.Network/networkInterfaces", false},
		{"network_security_group", "network_security_group", "Microsoft.Network/networkSecurityGroups", true},
		{"network_watcher", "network_watcher", "Microsoft.Network/networkWatchers", false},
		{"private_dns", "private_dns_zone", "Microsoft.Network/privateDnsZones", false},
		{"private_endpoint", "private_endpoint", "Microsoft.Network/privateEndpoints", false},
		{"private_endpoint", "private_link_service", "Microsoft.Network/privateLinkServices", false},
		{"public_ip", "public_ip", "Microsoft.Network/publicIPAddresses", false},
		{"public_ip", "public_ip_prefix", "Microsoft.Network/publicIPPrefixes", false},
		{"purview", "purview_account", "Microsoft.Purview/accounts", false},
		{"redis", "redis_cache", "Microsoft.Cache/redis", false},
		{"route_table", "route_table", "Microsoft.Network/routeTables", true},
		{"route_table", "route_filter", "Microsoft.Network/routeFilters", false},
		{"scaleset", "virtual_machine_scale_set", "Microsoft.Compute/virtualMachineScaleSets", false},
		{"ssh_public_key", "ssh_public_key", "Microsoft.Compute/sshPublicKeys", false},
		{"subnet", "subnet_service_endpoint_storage_policy", "Microsoft.Network/serviceEndpointPolicies", false},
		{"synapse", "synapse_private_link_hub", "Microsoft.Synapse/privateLinkHubs", false},
		{"virtual_machine", "linux_virtual_machine", "Microsoft.Compute/virtualMachines", false},
		{"virtual_network", "virtual_network", "Microsoft.Network/virtualNetworks", false},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			id := func(group string) string {
				return "/subscriptions/sub/resourceGroups/" + group + "/providers/" + tt.collection + "/main"
			}
			// Group names differ in case between ARM responses.
			items := make([]string, 0, 4)
			for _, group := range []string{"mc_apps", "nodes", "owned", "rg"} {
				items = append(items, `{"id":"`+id(group)+`","name":"main"}`)
			}
			path := "/subscriptions/sub/providers/" + tt.collection
			if tt.selector == "keyvault" {
				path = "/subscriptions/sub/resources"
			}
			tr := managedTransport{path: path, listing: `{"value":[` + strings.Join(items, ",") + `]}`}
			checkService(t, managedProvider(t, tt.selector, tr), []string{id("owned"), id("rg")}, "")
			// An omitted group must not pass for one that the user owns.
			tr.groups = `{"value":[{"name":"rg"},{"name":"owned"},{"name":"nodes"}]}`
			checkService(t, managedProvider(t, tt.selector, tr), nil, "missing from the resource group list")
			tr.groups, tr.allowManaged = "", true
			exact := tt.kind + "=" + id("nodes")
			checkService(t, managedProvider(t, tt.selector, tr, exact), []string{id("nodes")}, "")
			// The groups matter only for objects that the filters can retain. A
			// typed filter does not restrict children of the other parents.
			tr.groups = "none"
			checkService(t, managedProvider(t, tt.selector, tr, "Name=id;Value="+id("nodes")), []string{id("nodes")}, "")
			if !tt.children {
				checkService(t, managedProvider(t, tt.selector, tr, exact), []string{id("nodes")}, "")
			}
			// -R selects a managed group deliberately.
			scoped := managedProvider(t, tt.selector, managedTransport{groups: "none", allowManaged: true,
				path: "/subscriptions/sub/resourceGroups/nodes/providers/" + tt.collection, listing: `{"value":[` + items[1] + `]}`})
			scoped.resourceGroup = "nodes"
			if err := scoped.InitService(tt.selector, false); err != nil {
				t.Fatal(err)
			}
			checkService(t, scoped, []string{id("nodes")}, "")
		})
	}
}

func managedProvider(t *testing.T, selector string, tr managedTransport, filters ...string) *AzureProvider {
	t.Helper()
	opts := &arm.ClientOptions{DisableRPRegistration: true}
	opts.Transport = tr
	opts.Retry.MaxRetries = -1
	p := &AzureProvider{config: providerConfig{SubscriptionID: "sub", TenantID: "tenant"}, clientOptions: opts,
		credential: &stubTokenCredential{token: azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}}}
	if err := p.InitService(selector, false); err != nil {
		t.Fatal(err)
	}
	if err := p.Service.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestManagedGroupItself(t *testing.T) {
	const groups = "/subscriptions/sub/resourceGroups/"
	for filter, want := range map[string]string{
		"":                                   groups + "owned",
		"resource_group=" + groups + "nodes": groups + "nodes",
		// An object inside a managed group does not select the group.
		"managed_disk=" + groups + "nodes/providers/Microsoft.Compute/disks/main": groups + "owned",
	} {
		var filters []string
		if filter != "" {
			filters = append(filters, filter)
		}
		ids := []string{want}
		if want == groups+"owned" {
			ids = append(ids, groups+"rg")
		}
		checkService(t, managedProvider(t, "resource_group", managedTransport{}, filters...), ids, "")
	}
	scoped := managedProvider(t, "resource_group", managedTransport{groups: "none"})
	scoped.resourceGroup = "nodes"
	if err := scoped.InitService("resource_group", false); err != nil {
		t.Fatal(err)
	}
	checkService(t, scoped, []string{groups + "nodes"}, "")
	repeated := managedTransport{groups: `{"value":[],"nextLink":"https://management.azure.com` + groupsPath + `?api-version=2025-04-01"}`,
		path: "/subscriptions/sub/providers/Microsoft.Compute/disks", listing: `{"value":[{"id":"` + groups + `rg/providers/Microsoft.Compute/disks/main","name":"main"}]}`}
	for _, selector := range []string{"resource_group", "disk"} {
		if err := managedProvider(t, selector, repeated).Service.InitResources(); err == nil || !strings.Contains(err.Error(), "repeated ARM continuation") {
			t.Errorf("%s followed a repeated group listing: %v", selector, err)
		}
	}
}

// Exact child IDs must neither list the groups nor read any other parent.
func TestExactChildrenReadOneParent(t *testing.T) {
	const servers = "/providers/Microsoft.Sql/servers/"
	const rule = "/subscriptions/sub/resourceGroups/nodes" + servers + "main/firewallRules/office"
	tr := armResponses{
		"/subscriptions/sub/providers/Microsoft.Sql/servers": `{"value":[{"id":"/subscriptions/sub/resourceGroups/nodes` + servers + `main","name":"main"},
			{"id":"/subscriptions/sub/resourceGroups/rg` + servers + `other","name":"other"}]}`,
		strings.TrimSuffix(rule, "/office"): `{"value":[{"id":"` + rule + `","name":"office"}]}`,
	}
	resources, err := discoverARM(t, "database", "", tr, "mssql_firewall_rule="+rule)
	if err != nil || armIDs(resources) != rule {
		t.Fatalf("got %q, %v", armIDs(resources), err)
	}
}

// Parents without a resource of their own must not have their children read.
func TestManagedParentsAreNotRead(t *testing.T) {
	for _, tt := range []struct{ selector, collection, properties string }{
		{"aks", "Microsoft.ContainerService/managedClusters", `{"provisioningState":"Updating"}`},
		{"postgresql_flexible", "Microsoft.DBforPostgreSQL/flexibleServers", `{"state":"Updating"}`},
		{"subnet", "Microsoft.Network/virtualNetworks", `{}`},
		{"synapse", "Microsoft.Synapse/workspaces", `{}`},
	} {
		listing := `{"value":[{"id":"/subscriptions/sub/resourceGroups/nodes/providers/` + tt.collection + `/main","name":"main","properties":` + tt.properties + `}]}`
		tr := managedTransport{path: "/subscriptions/sub/providers/" + tt.collection, listing: listing}
		checkService(t, managedProvider(t, tt.selector, tr), []string{}, "")
	}
	const site = "/subscriptions/sub/resourceGroups/nodes/providers/Microsoft.Web/sites/main"
	tr := managedTransport{path: "/subscriptions/sub/providers/Microsoft.Web/sites", listing: `{"value":[{"id":"` + site + `","name":"main","kind":"app"}]}`}
	checkService(t, managedProvider(t, "app_service", tr), []string{}, "")
}
