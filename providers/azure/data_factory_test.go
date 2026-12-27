// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
)

type armTransport func(*http.Request) (int, string)

func (f armTransport) Do(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer test" {
		return nil, fmt.Errorf("unexpected request %s %s", req.Method, req.URL)
	}
	status, body := f(req)
	return &http.Response{Request: req, StatusCode: status, Status: http.StatusText(status), Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestDataFactoryDiscovery(t *testing.T) {
	// The API returns collection names in lower case. Keep each ID as it is.
	const factory = "/subscriptions/sub/resourceGroups/rg(1)/providers/Microsoft.DataFactory/factories/etl"
	const other = "/subscriptions/sub/resourceGroups/rg(1)/providers/Microsoft.DataFactory/factories/other"
	item := func(kind, name, properties string) string {
		return fmt.Sprintf(`{"id":"%s/%s/%s","name":"%s","etag":"e","properties":%s}`, factory, kind, name, name, properties)
	}
	pages := map[string]string{
		"/factories":                           `{"value":[{"id":"` + factory + `","name":"etl","location":"westus","properties":{"globalParameters":{"p":{"type":"String","value":"x"}}}}],"nextLink":"https://management.azure.com/more?api-version=2018-06-01&$skiptoken=a b;c"}`,
		"/more":                                `{"value":[{"id":"` + other + `","name":"other"}]}`,
		"/factories/etl/integrationRuntimes":   `{"value":[` + item("integrationruntimes", "auto", `{"type":"Managed","typeProperties":{"computeProperties":{"location":"AutoResolve"}}}`) + `,` + item("integrationruntimes", "null-ssis", `{"type":"Managed","typeProperties":{"ssisProperties":null}}`) + `,` + item("integrationruntimes", "ssis", `{"type":"Managed","typeProperties":{"ssisProperties":{"edition":"Standard"}}}`) + `,` + item("integrationruntimes", "hosted", `{"type":"SelfHosted"}`) + `,` + item("integrationruntimes", "new", `{"type":"Later"}`) + `,` + item("integrationruntimes", "none", `null`) + `]}`,
		"/factories/etl/linkedservices":        `{"value":[` + item("linkedservices", "vault-1", `{"type":"AzureKeyVault","typeProperties":{"baseUrl":"https://v"}}`) + `,` + item("linkedservices", "later", `{"type":"Later"}`) + `,` + item("linkedservices", "none", `null`) + `]}`,
		"/factories/etl/pipelines":             `{"value":[` + item("pipelines", "p", `{"activities":[{"name":"wait","type":"Wait","typeProperties":{"waitTimeInSeconds":1}}]}`) + `]}`,
		"/factories/etl/triggers":              `{"value":[` + item("triggers", "daily", `{"type":"ScheduleTrigger","typeProperties":{"recurrence":{}}}`) + `]}`,
		"/factories/etl/datasets":              `{"value":[` + item("datasets", "csv", `{"type":"DelimitedText","linkedServiceName":{"type":"LinkedServiceReference","referenceName":"x"}}`) + `]}`,
		"/factories/etl/dataflows":             `{"value":[` + item("dataflows", "flow", `{"type":"MappingDataFlow"}`) + `]}`,
		"/factories/other/integrationRuntimes": `{"value":[]}`,
		"/factories/other/linkedservices":      `{"value":[]}`,
		"/factories/other/pipelines":           `{"value":[]}`,
		"/factories/other/triggers":            `{"value":[]}`,
		"/factories/other/datasets":            `{"value":[]}`,
		"/factories/other/dataflows":           `{"value":[]}`,
	}
	want := []string{
		"azurerm_data_factory adf_etl " + factory,
		"azurerm_data_factory adf_other " + other,
		"azurerm_data_factory_integration_runtime_azure adfr_auto " + factory + "/integrationruntimes/auto",
		"azurerm_data_factory_integration_runtime_azure adfr_null_ssis " + factory + "/integrationruntimes/null-ssis",
		"azurerm_data_factory_integration_runtime_azure_ssis adfr_ssis " + factory + "/integrationruntimes/ssis",
		"azurerm_data_factory_integration_runtime_self_hosted adfr_hosted " + factory + "/integrationruntimes/hosted",
		"azurerm_data_factory_integration_runtime_azure adfr_new " + factory + "/integrationruntimes/new",
		"azurerm_data_factory_integration_runtime_azure adfr_none " + factory + "/integrationruntimes/none",
		"azurerm_data_factory_linked_service_key_vault adf_vault_1 " + factory + "/linkedservices/vault-1",
		"azurerm_data_factory_pipeline adfp_p " + factory + "/pipelines/p",
		"azurerm_data_factory_trigger_schedule adf_daily " + factory + "/triggers/daily",
		"azurerm_data_factory_dataset_delimited_text adf_csv " + factory + "/datasets/csv",
		"azurerm_data_factory_data_flow adfl_flow " + factory + "/dataflows/flow",
	}
	discover := func(group string, denied string) ([]string, []string, error) {
		var requests []string
		options := &arm.ClientOptions{}
		options.Retry.MaxRetries = -1
		options.Transport = armTransport(func(req *http.Request) (int, string) {
			if req.URL.Path == "/subscriptions/sub/resourcegroups" || req.URL.Path == "/subscriptions/sub/resourceGroups/rg(1)" {
				return http.StatusOK, `{"value":[{"name":"rg(1)"}],"name":"rg(1)"}`
			}
			requests = append(requests, req.URL.String())
			_, path, ok := strings.Cut(req.URL.Path, "/providers/Microsoft.DataFactory")
			if !ok {
				path = req.URL.Path
			}
			if path == denied {
				return http.StatusForbidden, `{"error":{"code":"AuthorizationFailed","message":"no access"}}`
			}
			body, ok := pages[path]
			if !ok || req.URL.Query().Get("api-version") != "2018-06-01" {
				t.Errorf("unexpected request %s", req.URL)
				return http.StatusNotFound, `{}`
			}
			return http.StatusOK, body
		})
		p := &AzureProvider{
			config: providerConfig{SubscriptionID: "sub"}, resourceGroup: group, clientOptions: options,
			credential: &stubTokenCredential{token: azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}},
		}
		if err := p.InitService("data_factory", false); err != nil {
			t.Fatal(err)
		}
		err := p.Service.InitResources()
		var got []string
		for _, r := range p.Service.GetResources() {
			got = append(got, r.InstanceInfo.Type+" "+strings.TrimPrefix(r.ResourceName, "tfer--")+" "+r.InstanceState.ID)
		}
		return got, requests, err
	}
	for group, scope := range map[string]string{"": "", "rg(1)": "/resourceGroups/rg%281%29"} {
		got, requests, err := discover(group, "")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if first := "https://management.azure.com/subscriptions/sub" + scope + "/providers/Microsoft.DataFactory/factories?api-version=2018-06-01"; requests[0] != first {
			t.Errorf("got request %s, want %s", requests[0], first)
		}
		if nested := "https://management.azure.com/subscriptions/sub/resourceGroups/rg%281%29/providers/Microsoft.DataFactory/factories/etl/integrationRuntimes?api-version=2018-06-01"; requests[2] != nested {
			t.Errorf("got request %s, want %s", requests[2], nested)
		}
	}
	if _, requests, _ := discover("", ""); requests[1] != "https://management.azure.com/more?%24skiptoken=a+b%3Bc&api-version=2018-06-01" {
		t.Errorf("got next page %s", requests[1])
	}
	for _, denied := range []string{"/factories", "/more", "/factories/etl/triggers"} {
		_, _, err := discover("", denied)
		if failure, ok := errors.AsType[*azcore.ResponseError](err); !ok || failure.StatusCode != http.StatusForbidden || failure.ErrorCode != "AuthorizationFailed" {
			t.Errorf("denied %s: got %v", denied, err)
		}
	}
}
