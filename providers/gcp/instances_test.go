// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/zclconf/go-cty/cty"
)

func TestGCPInstanceVLANs(t *testing.T) {
	attrs := map[string]string{
		"network_interface.#":         "3",
		"network_interface.0.network": "primary",
		"network_interface.0.vlan":    "0",
		"network_interface.1.network": "tagged",
		"network_interface.1.vlan":    "255",
		"network_interface.2.network": "other",
	}
	vm := terraformutils.NewResource("vm", "vm", "google_compute_instance", "google", attrs, nil, nil)
	typ := cty.Object(map[string]cty.Type{
		"network_interface": cty.List(cty.Object(map[string]cty.Type{"network": cty.String, "vlan": cty.Number})),
	})
	if err := vm.ParseTFstate(terraformutils.NewFlatmapParser(vm.InstanceState.Attributes, nil, nil), typ); err != nil {
		t.Fatal(err)
	}
	g := &InstancesGenerator{}
	g.SetResources([]terraformutils.Resource{vm})
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	nics := g.Resources[0].Item["network_interface"].([]interface{})
	if len(nics) != 3 || nics[0].(map[string]interface{})["network"] != "primary" || nics[1].(map[string]interface{})["vlan"] != "255" {
		t.Fatalf("lost a network or valid VLAN: %v", nics)
	}
	for _, i := range []int{0, 2} {
		if _, present := nics[i].(map[string]interface{})["vlan"]; present {
			t.Errorf("untagged network_interface.%d has an explicit VLAN: %v", i, nics[i])
		}
	}
	if g.Resources[0].InstanceState.Attributes["network_interface.0.vlan"] != "0" {
		t.Error("configuration cleanup changed the provider's refreshed state")
	}
}
