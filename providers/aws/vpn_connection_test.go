// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/zclconf/go-cty/cty"
)

func refreshedVpnConnection(t *testing.T, attrs map[string]cty.Value) terraformutils.Resource {
	t.Helper()
	refreshed := cty.ObjectVal(attrs)
	r := terraformutils.NewSimpleResource("vpn-1", "vpn-1", "aws_vpn_connection", "aws", VpnConnectionAllowEmptyValues)
	r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(refreshed, refreshed.Type(), 0)
	if err := r.ParseTFstate(terraformutils.NewFlatmapParser(r.InstanceState.Attributes, nil, nil), refreshed.Type()); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestVpnConnectionArgumentsTheProviderRejects(t *testing.T) {
	for _, tc := range []struct {
		gateway string
		dropped []string
	}{
		{"vpn_gateway_id", []string{"enable_acceleration", "tunnel_bandwidth"}},
		{"transit_gateway_id", nil},
		{"vpn_concentrator_id", []string{"enable_acceleration"}},
	} {
		t.Run(tc.gateway, func(t *testing.T) {
			attrs := map[string]cty.Value{
				"id":                            cty.StringVal("vpn-1"),
				tc.gateway:                      cty.StringVal("gateway"),
				"enable_acceleration":           cty.False,
				"tunnel_bandwidth":              cty.StringVal("standard"),
				"tunnel1_dpd_timeout_seconds":   cty.NumberIntVal(0),
				"tunnel1_rekey_fuzz_percentage": cty.NumberIntVal(0),
				"tunnel2_dpd_timeout_seconds":   cty.NumberIntVal(45),
			}
			var g VpnConnectionGenerator
			g.Resources = []terraformutils.Resource{refreshedVpnConnection(t, attrs)}
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			dropped := append([]string{"tunnel1_dpd_timeout_seconds"}, tc.dropped...)
			for name := range attrs {
				if _, kept := g.Resources[0].Item[name]; kept == slices.Contains(dropped, name) {
					t.Errorf("%s: kept = %t", name, kept)
				}
			}
		})
	}
}

func TestVpnConnectionKeysAreNotWritten(t *testing.T) {
	const cidr = "169.254.10.0/30"
	r := refreshedVpnConnection(t, map[string]cty.Value{
		"id":                             cty.StringVal("vpn-1"),
		"customer_gateway_id":            cty.StringVal("cgw-1"),
		"customer_gateway_configuration": cty.StringVal("<pre_shared_key>" + plantedSecret + "</pre_shared_key>"),
		"tunnel1_inside_cidr":            cty.StringVal(cidr),
		"tunnel1_preshared_key":          cty.StringVal(plantedSecret),
		"tunnel2_preshared_key":          cty.StringVal(plantedSecret),
	})
	var g VpnConnectionGenerator
	g.Resources = []terraformutils.Resource{r}
	if err := credentialtest.Convert(&g); err != nil {
		t.Fatal(err)
	}

	config, err := terraformutils.HclPrintResource(g.Resources, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	state, err := terraformutils.PrintTfState(g.Resources)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := json.Marshal(g.Resources)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"configuration": config, "state": state, "saved plan": plan} {
		if bytes.Contains(data, []byte(plantedSecret)) {
			t.Errorf("%s contains a pre-shared key", name)
		}
		// The provider uses this range to tell the tunnels apart without a key.
		if !bytes.Contains(data, []byte(cidr)) {
			t.Errorf("%s lost the tunnel range", name)
		}
	}
}

func TestVpnConnectionFilterDeletedState(t *testing.T) {
	g := VpnConnectionGenerator{}
	output := &ec2.DescribeVpnConnectionsOutput{
		VpnConnections: []types.VpnConnection{
			{VpnConnectionId: aws.String("vpn-available"), State: types.VpnStateAvailable},
			{VpnConnectionId: aws.String("vpn-pending"), State: types.VpnStatePending},
			{VpnConnectionId: aws.String("vpn-deleted"), State: types.VpnStateDeleted},
			{VpnConnectionId: aws.String("vpn-deleting"), State: types.VpnStateDeleting},
		},
	}

	resources := g.createResources(output)

	if len(resources) != 2 {
		t.Fatalf("expected 2 resources (available+pending), got %d", len(resources))
	}

	expectedIDs := map[string]bool{
		"vpn-available": false,
		"vpn-pending":   false,
	}
	for _, r := range resources {
		expectedIDs[r.InstanceState.ID] = true
	}
	for id, found := range expectedIDs {
		if !found {
			t.Errorf("expected resource %s not found", id)
		}
	}
}

func TestVpnConnectionEmptyOutput(t *testing.T) {
	g := VpnConnectionGenerator{}
	output := &ec2.DescribeVpnConnectionsOutput{
		VpnConnections: []types.VpnConnection{},
	}

	resources := g.createResources(output)

	if len(resources) != 0 {
		t.Fatalf("expected 0 resources, got %d", len(resources))
	}
}
