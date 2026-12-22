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

const sqlServerID = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Sql/servers/example"

type sqlDiscoveryTransport struct{}

func (sqlDiscoveryTransport) Do(req *http.Request) (*http.Response, error) {
	var body string
	switch req.URL.Path {
	case "/subscriptions/sub/providers/Microsoft.Sql/servers", "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Sql/servers":
		body = `{"value":[{"id":"` + sqlServerID + `","name":"example"}]}`
	case "/subscriptions/sub/resourcegroups":
		body = `{"value":[{"name":"rg"}]}`
	case sqlServerID + "/databases":
		body = `{"value":[{"name":"master"},{"id":"` + sqlServerID + `/databases/orders","name":"orders"}]}`
	case sqlServerID + "/elasticPools":
		body = `{"value":[{"id":"` + sqlServerID + `/elasticPools/team","name":"team","properties":{"state":"Ready"}},{"properties":{"state":"Creating"}}]}`
	case sqlServerID + "/failoverGroups":
		body = `{"value":[{"id":"` + sqlServerID + `/failoverGroups/dr","name":"dr","properties":{"replicationRole":"Primary"}},{"properties":{"replicationRole":"Secondary"}}]}`
	case sqlServerID + "/virtualNetworkRules":
		body = `{"value":[{"id":"` + sqlServerID + `/virtualNetworkRules/allow","name":"allow","properties":{"state":"Ready"}},{"properties":{"state":"Deleting"}}]}`
	case sqlServerID + "/firewallRules":
		body = `{"value":[{"id":"` + sqlServerID + `/firewallRules/office","name":"office"}]}`
	default:
		return nil, fmt.Errorf("unexpected database discovery: %s", req.URL.Path)
	}
	return &http.Response{
		Request: req, StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)),
	}, nil
}

func TestDatabaseDiscoversOnlyAzureSQL(t *testing.T) {
	for _, group := range []string{"", "rg"} {
		options := &arm.ClientOptions{}
		options.Transport = sqlDiscoveryTransport{}
		options.Retry.MaxRetries = -1
		provider := AzureProvider{
			config:        providerConfig{SubscriptionID: "sub"},
			resourceGroup: group,
			clientOptions: options,
			credential:    &stubTokenCredential{token: azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}},
		}
		if err := provider.InitService("database", false); err != nil {
			t.Fatal(err)
		}
		if err := provider.Service.InitResources(); err != nil {
			t.Fatal(err)
		}
		got := provider.Service.GetResources()
		want := map[string]string{
			"azurerm_mssql_server":               sqlServerID,
			"azurerm_mssql_database":             sqlServerID + "/databases/orders",
			"azurerm_mssql_elasticpool":          sqlServerID + "/elasticPools/team",
			"azurerm_mssql_failover_group":       sqlServerID + "/failoverGroups/dr",
			"azurerm_mssql_firewall_rule":        sqlServerID + "/firewallRules/office",
			"azurerm_mssql_virtual_network_rule": sqlServerID + "/virtualNetworkRules/allow",
		}
		for _, r := range got {
			if id, ok := want[r.InstanceInfo.Type]; !ok || id != r.InstanceState.ID {
				t.Errorf("group %q: unexpected %s with ID %s", group, r.InstanceInfo.Type, r.InstanceState.ID)
			}
			delete(want, r.InstanceInfo.Type)
			if _, ok := r.AdditionalFields["administrator_login_password"]; ok {
				t.Error("generated an unknown administrator password")
			}
		}
		if len(want) > 0 {
			t.Fatalf("group %q: missing SQL resources: %v", group, want)
		}
	}
}
