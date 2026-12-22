// SPDX-License-Identifier: Apache-2.0

package azure

import (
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
	allowManaged  bool
}

func (tr managedTransport) Do(req *http.Request) (*http.Response, error) {
	body := `{"value":[]}`
	switch path := req.URL.Path; {
	case path == groupsPath:
		body = `{"value":[{"id":"/subscriptions/sub/resourceGroups/rg","name":"rg"},
			{"id":"/subscriptions/sub/resourceGroups/MC_apps","name":"MC_apps","managedBy":"/cluster"},
			{"id":"/subscriptions/sub/resourceGroups/nodes","name":"nodes","managedBy":"/cluster"}]}`
	case strings.EqualFold(path, tr.path):
		body = tr.listing
	case !tr.allowManaged && !strings.Contains(path, "/resourceGroups/rg/"):
		// Empty sibling collections of the same selector.
		if strings.Contains(strings.ToLower(path), "/resourcegroups/") {
			return nil, fmt.Errorf("read a managed object: %s", path)
		}
	}
	return &http.Response{Request: req, StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestManagedGroupsAreSkipped(t *testing.T) {
	for _, tt := range []struct{ selector, kind, collection string }{
		{"analysis", "analysis_services_server", "Microsoft.AnalysisServices/servers"},
		{"application_gateway", "application_gateway", "Microsoft.Network/applicationGateways"},
		{"container", "container_group", "Microsoft.ContainerInstance/containerGroups"},
		{"container", "container_registry", "Microsoft.ContainerRegistry/registries"},
		{"cosmosdb", "cosmosdb_account", "Microsoft.DocumentDB/databaseAccounts"},
		{"data_factory", "data_factory", "Microsoft.DataFactory/factories"},
		{"database", "mssql_server", "Microsoft.Sql/servers"},
		{"databricks", "databricks_workspace", "Microsoft.Databricks/workspaces"},
		{"disk", "managed_disk", "Microsoft.Compute/disks"},
		{"dns", "dns_zone", "Microsoft.Network/dnsZones"},
		{"eventhub", "eventhub_namespace", "Microsoft.EventHub/namespaces"},
		{"keyvault", "key_vault", "Microsoft.KeyVault/vaults"},
		{"load_balancer", "lb", "Microsoft.Network/loadBalancers"},
		{"log_analytics", "log_analytics_workspace", "Microsoft.OperationalInsights/workspaces"},
		{"management_lock", "management_lock", "Microsoft.Authorization/locks"},
		{"network_interface", "network_interface", "Microsoft.Network/networkInterfaces"},
		{"network_security_group", "network_security_group", "Microsoft.Network/networkSecurityGroups"},
		{"network_watcher", "network_watcher", "Microsoft.Network/networkWatchers"},
		{"private_dns", "private_dns_zone", "Microsoft.Network/privateDnsZones"},
		{"private_endpoint", "private_endpoint", "Microsoft.Network/privateEndpoints"},
		{"private_endpoint", "private_link_service", "Microsoft.Network/privateLinkServices"},
		{"public_ip", "public_ip", "Microsoft.Network/publicIPAddresses"},
		{"public_ip", "public_ip_prefix", "Microsoft.Network/publicIPPrefixes"},
		{"purview", "purview_account", "Microsoft.Purview/accounts"},
		{"redis", "redis_cache", "Microsoft.Cache/redis"},
		{"route_table", "route_table", "Microsoft.Network/routeTables"},
		{"route_table", "route_filter", "Microsoft.Network/routeFilters"},
		{"scaleset", "virtual_machine_scale_set", "Microsoft.Compute/virtualMachineScaleSets"},
		{"ssh_public_key", "ssh_public_key", "Microsoft.Compute/sshPublicKeys"},
		{"subnet", "subnet_service_endpoint_storage_policy", "Microsoft.Network/serviceEndpointPolicies"},
		{"synapse", "synapse_private_link_hub", "Microsoft.Synapse/privateLinkHubs"},
		{"virtual_machine", "linux_virtual_machine", "Microsoft.Compute/virtualMachines"},
		{"virtual_network", "virtual_network", "Microsoft.Network/virtualNetworks"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			id := func(group string) string {
				return "/subscriptions/sub/resourceGroups/" + group + "/providers/" + tt.collection + "/main"
			}
			// Group names differ in case between ARM responses.
			items := make([]string, 0, 3)
			for _, group := range []string{"mc_apps", "nodes", "rg"} {
				items = append(items, `{"id":"`+id(group)+`","name":"main"}`)
			}
			path := "/subscriptions/sub/providers/" + tt.collection
			if tt.selector == "keyvault" {
				path = "/subscriptions/sub/resources"
			}
			tr := managedTransport{path: path, listing: `{"value":[` + strings.Join(items, ",") + `]}`}
			checkService(t, managedProvider(t, tt.selector, tr), []string{id("rg")}, "")
			tr.allowManaged = true
			checkService(t, managedProvider(t, tt.selector, tr, tt.kind+"="+id("nodes")), []string{id("nodes")}, "")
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
		"":                                   groups + "rg",
		"resource_group=" + groups + "nodes": groups + "nodes",
		// An object inside a managed group does not select the group.
		"managed_disk=" + groups + "nodes/providers/Microsoft.Compute/disks/main": groups + "rg",
	} {
		var filters []string
		if filter != "" {
			filters = append(filters, filter)
		}
		checkService(t, managedProvider(t, "resource_group", managedTransport{}, filters...), []string{want}, "")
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
