// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/datafactory/armdatafactory/v11"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// The SDK decodes a type that it does not know into the base type, so a name
// that Azure never sends cannot match any object of a factory.
func TestDataFactoryTypesExist(t *testing.T) {
	known := func(kind string) bool {
		data, err := json.Marshal(map[string]any{"properties": map[string]any{"type": kind}})
		if err != nil {
			t.Fatal(err)
		}
		var dataset armdatafactory.DatasetResource
		var service armdatafactory.LinkedServiceResource
		var runtime armdatafactory.IntegrationRuntimeResource
		var trigger armdatafactory.TriggerResource
		for _, v := range []json.Unmarshaler{&dataset, &service, &runtime, &trigger} {
			if err := v.UnmarshalJSON(data); err != nil {
				t.Fatal(err)
			}
		}
		_, datasetBase := dataset.Properties.(*armdatafactory.Dataset)
		_, serviceBase := service.Properties.(*armdatafactory.LinkedService)
		_, runtimeBase := runtime.Properties.(*armdatafactory.IntegrationRuntime)
		_, triggerBase := trigger.Properties.(*armdatafactory.Trigger)
		return !datasetBase || !serviceBase || !runtimeBase || !triggerBase
	}
	if known("NoSuchType") {
		t.Fatal("the SDK accepts any type")
	}
	for kind := range SupportedResources {
		// getIntegrationRuntimeType returns this one, not Azure.
		if kind != "IntegrationRuntime" && !known(kind) {
			t.Errorf("Azure has no Data Factory type %q", kind)
		}
	}
}

func TestSecurityCenterWithResourceGroupIsReported(t *testing.T) {
	for _, service := range []string{"security_center_contact", "security_center_subscription_pricing"} {
		var skips importreport.Skips
		p := inventoryProvider(t, service, &inventoryTransport{})
		p.Service.CollectSkips(&skips)
		if err := p.Service.InitResources(); err != nil {
			t.Fatal(err)
		}
		if want := []importreport.Skip{{Reason: importreport.ReasonOperatorInput, Type: "azurerm_" + service, Unselected: 1}}; !slices.Equal(skips.All(), want) {
			t.Errorf("got skips %v, want %v", skips.All(), want)
		}
	}
}
