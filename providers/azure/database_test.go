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
	body := `{"value":[]}`
	switch req.URL.Path {
	case "/subscriptions/sub/providers/Microsoft.Sql/servers", "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Sql/servers":
		body = `{"value":[{"id":"` + sqlServerID + `","name":"example"}]}`
	case sqlServerID + "/databases":
		body = `{"value":[{"id":"` + sqlServerID + `/databases/orders","name":"orders"}]}`
	default:
		if !strings.HasPrefix(req.URL.Path, sqlServerID+"/") {
			return nil, fmt.Errorf("unexpected database discovery: %s", req.URL.Path)
		}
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
		if len(got) != 2 || got[0].InstanceInfo.Type != "azurerm_mssql_server" || got[0].InstanceState.ID != sqlServerID ||
			got[1].InstanceInfo.Type != "azurerm_mssql_database" || got[1].InstanceState.ID != sqlServerID+"/databases/orders" {
			t.Fatalf("group %q: expected the SQL server and its database, got %+v", group, got)
		}
	}
}
