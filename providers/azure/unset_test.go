// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"encoding/json"
	"errors"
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
		{"azurerm_storage_container", &StorageContainerGenerator{}, `{"name":"a","encryption_scope_override_enabled":"true"}`, `{"name":"a"}`},
		{"azurerm_storage_container", &StorageContainerGenerator{},
			`{"default_encryption_scope":"a","encryption_scope_override_enabled":"true"}`, `{"default_encryption_scope":"a","encryption_scope_override_enabled":"true"}`},
		{"azurerm_linux_virtual_machine", &VirtualMachineGenerator{}, `{"name":"a","platform_fault_domain":"-1"}`, `{"name":"a"}`},
		{"azurerm_windows_virtual_machine", &VirtualMachineGenerator{},
			`{"platform_fault_domain":"0","virtual_machine_scale_set_id":"b"}`, `{"platform_fault_domain":"0","virtual_machine_scale_set_id":"b"}`},
	} {
		r := terraformutils.NewSimpleResource("one", "one", tc.kind, "azurerm", nil)
		var want map[string]any
		if err := errors.Join(json.Unmarshal([]byte(tc.item), &r.Item), json.Unmarshal([]byte(tc.want), &want)); err != nil {
			t.Fatal(err)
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
