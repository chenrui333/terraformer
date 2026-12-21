// SPDX-License-Identifier: Apache-2.0

package azure

import (
	"encoding/json"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestSplitNetworkOwnership(t *testing.T) {
	for _, tc := range []struct {
		selector, parent, field, child string
	}{
		{"network_security_group", "azurerm_network_security_group", "security_rule", "azurerm_network_security_rule"},
		{"route_table", "azurerm_route_table", "route", "azurerm_route"},
	} {
		t.Run(tc.selector, func(t *testing.T) {
			g := (&AzureProvider{}).GetSupportedService()[tc.selector]
			parent := terraformutils.NewSimpleResource("parent", "parent", tc.parent, "azurerm", nil)
			parent.Item = map[string]any{"name": "parent", tc.field: []any{map[string]any{"name": "child"}}}
			parent.InstanceState.Attributes[tc.field+".#"] = "1"
			child := terraformutils.NewSimpleResource("parent/child", "child", tc.child, "azurerm", nil)
			child.Item = map[string]any{"name": "child"}
			g.SetResources([]terraformutils.Resource{parent, child})
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			got := g.GetResources()
			if _, exists := got[0].Item[tc.field]; exists || got[0].InstanceState.Attributes[tc.field+".#"] != "1" || got[1].Item["name"] != "child" {
				t.Fatalf("expected standalone child ownership and preserved parent state: %+v", got)
			}
		})
	}
}

func TestSubnetAbsentWriteOnlyCounters(t *testing.T) {
	g := &SubnetGenerator{}
	g.AppendSimpleResource("subnet", "subnet", "azurerm_subnet")
	g.Resources[0].Item = map[string]any{"network_security_group_id_wo_version": "0", "route_table_id_wo_version": json.Number("0"), "default_outbound_access_enabled": "false"}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if item := g.Resources[0].Item; len(item) != 1 || item["default_outbound_access_enabled"] != "false" {
		t.Fatalf("want only explicit subnet configuration, got %v", item)
	}
}
