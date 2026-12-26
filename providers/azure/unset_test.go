// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// AzureRM reads an unset number as zero, but rejects zero in configuration.
func TestUnsetNumbersAreLeftOut(t *testing.T) {
	for _, tc := range []struct {
		kind       string
		service    terraformutils.ServiceGenerator
		item, want string
	}{
		{"azurerm_application_gateway", &ApplicationGatewayGenerator{},
			`{"autoscale_configuration":[{"min_capacity":"0","max_capacity":"0"}],"request_routing_rule":[{"name":"a","priority":"0"},{"name":"b","priority":"10"}]}`,
			`{"autoscale_configuration":[{"min_capacity":"0"}],"request_routing_rule":[{"name":"a"},{"name":"b","priority":"10"}]}`},
		{"azurerm_data_factory_linked_service_azure_databricks", &DataFactoryGenerator{},
			`{"instance_pool":[{"min_number_of_workers":"2","max_number_of_workers":"0"}]}`,
			`{"instance_pool":[{"min_number_of_workers":"2"}]}`},
		{"azurerm_data_factory_linked_service_azure_databricks", &DataFactoryGenerator{},
			`{"new_cluster_config":[{"min_number_of_workers":"2","max_number_of_workers":"0"}]}`,
			`{"new_cluster_config":[{"min_number_of_workers":"2"}]}`},
		{"azurerm_data_factory_integration_runtime_azure_ssis", &DataFactoryGenerator{},
			`{"copy_compute_scale":[{"data_integration_unit":"16","time_to_live":"0"}],"pipeline_external_compute_scale":[{"number_of_external_nodes":"0","number_of_pipeline_nodes":"0","time_to_live":"10"}]}`,
			`{"copy_compute_scale":[{"data_integration_unit":"16"}],"pipeline_external_compute_scale":[{"time_to_live":"10"}]}`},
	} {
		r := terraformutils.NewSimpleResource("one", "one", tc.kind, "azurerm", nil)
		var want map[string]any
		for text, target := range map[string]*map[string]any{tc.item: &r.Item, tc.want: &want} {
			if err := json.Unmarshal([]byte(text), target); err != nil {
				t.Fatal(err)
			}
		}
		tc.service.SetResources([]terraformutils.Resource{r})
		if err := tc.service.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if got := tc.service.GetResources()[0].Item; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: configuration = %v, want %v", tc.kind, got, want)
		}
	}
}
